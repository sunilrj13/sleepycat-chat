package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"lanmsg/internal/autostart"
	"lanmsg/internal/config"
	"lanmsg/internal/discovery"
	"lanmsg/internal/notify"
	"lanmsg/internal/protocol"
	"lanmsg/internal/storage"
	"lanmsg/internal/transfer"
	"lanmsg/internal/transport"
)

// SidebarItem represents a peer or LAN group shown in the left WhatsApp-style sidebar.
type SidebarItem struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	DisplayName   string   `json:"display_name"`
	CustomName    string   `json:"custom_name,omitempty"`
	StatusText    string   `json:"status_text,omitempty"`
	Kind          string   `json:"kind"` // "dm" or "group"
	Online        bool     `json:"online"`
	Pinned        bool     `json:"pinned"`
	Muted         bool     `json:"muted"`
	IP            string   `json:"ip"`
	Port          int      `json:"port"`
	LastSeen      int64    `json:"last_seen"`
	UnreadCount   int      `json:"unread_count"`
	LastMessage   string   `json:"last_message"`
	LastMessageAt int64    `json:"last_message_at"`
	MemberIDs       []string `json:"member_ids,omitempty"`
	CertFingerprint string   `json:"cert_fingerprint,omitempty"`
	IsSelf          bool     `json:"is_self,omitempty"`
}

// MessageView enriches a stored Message with any associated transfer metadata and reactions.
type MessageView struct {
	storage.Message
	Transfer  *storage.TransferRecord `json:"transfer,omitempty"`
	Reactions []storage.Reaction      `json:"reactions,omitempty"`
}

// ToastEvent notifies the frontend UI of queued/sent/delivered/read/received events.
type ToastEvent struct {
	Kind   string `json:"kind"` // "queued", "sent", "delivered", "read", "received", "error"
	Title  string `json:"title"`
	Body   string `json:"body"`
	ChatID string `json:"chat_id"`
}

type peerSnapshot struct {
	DisplayName string
	StatusText  string
	IP          string
	Port        int
	Online      bool
}

// Service is the main application controller managing storage and background networking.
type Service struct {
	dataDir     string
	db          *storage.DB
	node        *transport.Node
	discovery   *discovery.Service
	transferMgr *transfer.Manager
	emit        func(event string, data any)

	DisableOSNotifications bool

	mu            sync.Mutex
	settings      config.Settings
	ctx           context.Context
	boundPort     int
	windowFocused bool
	flushing      map[string]bool
	peerState     map[string]peerSnapshot
	onUnread      func(int)
	pickFilesFn   func() ([]string, error)
	pickFolderFn  func() (string, error)
}

// NewService initializes local storage, identity certificate, transfer manager, and transport node.
func NewService(dataDir string, emit func(event string, data any)) (*Service, error) {
	if emit == nil {
		emit = func(string, any) {}
	}
	settings, err := config.LoadOrInit(dataDir)
	if err != nil {
		return nil, err
	}
	db, err := storage.Open(filepath.Join(dataDir, "lanmsg.db"))
	if err != nil {
		return nil, err
	}
	_ = db.MarkAllPeersOffline()

	cert, _, err := protocol.EnsureIdentityCert(filepath.Join(dataDir, "certs"), settings.PeerID)
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	svc := &Service{
		dataDir:   dataDir,
		db:        db,
		settings:  settings,
		emit:      emit,
		flushing:  make(map[string]bool),
		peerState: make(map[string]peerSnapshot),
	}

	outboxDir := filepath.Join(dataDir, "outbox")
	svc.transferMgr = transfer.NewManager(settings.DownloadDir, outboxDir, settings.MaxAutoDownloadMB, func(ev transfer.ProgressEvent) {
		svc.emit("transfer:progress", ev)
	})
	svc.node = transport.NewNode(settings.PeerID, settings.DisplayName, settings.ListenPort, cert, db, svc)
	return svc, nil
}

// SetUnreadCallback sets an optional callback invoked whenever total unread count changes (used by tray).
func (s *Service) SetUnreadCallback(fn func(int)) {
	s.mu.Lock()
	s.onUnread = fn
	s.mu.Unlock()
}

// SetFilePickers injects native OS file/folder dialogs from the UI shell.
func (s *Service) SetFilePickers(pickFiles func() ([]string, error), pickFolder func() (string, error)) {
	s.mu.Lock()
	s.pickFilesFn = pickFiles
	s.pickFolderFn = pickFolder
	s.mu.Unlock()
}

// PickFiles opens a native multi-file picker and returns selected paths without sending immediately.
func (s *Service) PickFiles() ([]string, error) {
	s.mu.Lock()
	fn := s.pickFilesFn
	s.mu.Unlock()
	if fn == nil {
		return nil, errors.New("file picker unavailable")
	}
	return fn()
}

// PickFolder opens a native folder picker and returns the selected path without sending immediately.
func (s *Service) PickFolder() (string, error) {
	s.mu.Lock()
	fn := s.pickFolderFn
	s.mu.Unlock()
	if fn == nil {
		return "", errors.New("folder picker unavailable")
	}
	return fn()
}

// PickAndSendFiles opens a native multi-file picker and sends/queues selected files.
func (s *Service) PickAndSendFiles(chatID string) ([]storage.TransferRecord, error) {
	s.mu.Lock()
	fn := s.pickFilesFn
	s.mu.Unlock()
	if fn == nil {
		return nil, errors.New("file picker unavailable")
	}
	paths, err := fn()
	if err != nil || len(paths) == 0 {
		return nil, err
	}
	return s.SendFiles(chatID, paths)
}

// PickAndSendFolder opens a native folder picker and sends/queues the selected folder.
func (s *Service) PickAndSendFolder(chatID string) ([]storage.TransferRecord, error) {
	s.mu.Lock()
	fn := s.pickFolderFn
	s.mu.Unlock()
	if fn == nil {
		return nil, errors.New("folder picker unavailable")
	}
	folder, err := fn()
	if err != nil || strings.TrimSpace(folder) == "" {
		return nil, err
	}
	return s.SendFiles(chatID, []string{folder})
}

// PickDownloadFolder opens a native folder picker for changing the auto-download directory.
func (s *Service) PickDownloadFolder() (string, error) {
	s.mu.Lock()
	fn := s.pickFolderFn
	s.mu.Unlock()
	if fn == nil {
		return "", errors.New("folder picker unavailable")
	}
	return fn()
}

// Start launches the TLS/TCP listener and LAN UDP discovery service.
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	s.ctx = ctx
	st := s.settings
	s.mu.Unlock()

	bindIP := strings.TrimSpace(os.Getenv("PINGBOX_BIND_IP"))
	if bindIP != "" {
		s.node.SetBindAddr(bindIP)
	}
	port, err := s.node.Start(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.boundPort = port
	s.mu.Unlock()
	s.ensureSelfPeer()

	if st.DiscoveryPort > 0 {
		disc := discovery.New(
			st.PeerID,
			st.DisplayName,
			port,
			st.DiscoveryPort,
			s.onPeerDiscovered,
			s.onPeerBye,
			s.onPeerTimeout,
		)
		if bindIP != "" {
			disc.BindAddr = bindIP
			if parsed := net.ParseIP(bindIP); parsed != nil && parsed.IsLoopback() {
				// Windows does not broadcast across 127.0.0.x aliases, so target
				// local loopback test peers directly for automatic discovery.
				for i := 1; i <= 8; i++ {
					disc.TargetAddrs = append(disc.TargetAddrs, net.IPv4(127, 0, 0, byte(i)))
				}
			}
		}
		if err := disc.Start(ctx); err != nil {
			// Continue running in manual-IP mode if UDP broadcast port is unavailable.
			s.emitToast("error", "LAN Discovery", fmt.Sprintf("UDP port %d unavailable; manual IP still works.", st.DiscoveryPort), "")
		} else {
			disc.UpdateStatusText(st.StatusText)
			s.mu.Lock()
			s.discovery = disc
			s.mu.Unlock()
		}
	}
	return nil
}

// BoundPort returns the active TCP listening port.
func (s *Service) BoundPort() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.boundPort
}

// SetListenPort overrides the TCP listen port before Start (0 picks an ephemeral port).
func (s *Service) SetListenPort(port int) {
	s.mu.Lock()
	s.settings.ListenPort = port
	s.mu.Unlock()
	s.node.SetListenPort(port)
}

// TrimMemory asks SQLite to checkpoint and release unused cache pages.
func (s *Service) TrimMemory() {
	if s.db != nil {
		s.db.ShrinkMemory()
	}
}

// Shutdown sends BYE over LAN discovery, closes transport connections, and closes SQLite cleanly.
func (s *Service) Shutdown() {
	s.mu.Lock()
	disc := s.discovery
	s.mu.Unlock()
	if disc != nil {
		_ = disc.SendBye()
	}
	s.node.ClosePool()
	_ = s.db.Close()
}

// SetWindowFocused tracks whether the desktop window currently has focus.
func (s *Service) SetWindowFocused(focused bool) {
	s.mu.Lock()
	s.windowFocused = focused
	s.mu.Unlock()
}

// GetSelf returns the local user's PeerID and DisplayName.
func (s *Service) GetSelf() storage.Peer {
	s.mu.Lock()
	st := s.settings
	port := s.boundPort
	s.mu.Unlock()
	return storage.Peer{
		PeerID:      st.PeerID,
		DisplayName: st.DisplayName,
		Port:        port,
		Online:      true,
	}
}

// GetSettings returns the current application settings.
func (s *Service) GetSettings() config.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// UpdateSettings saves updated user preferences and updates active services.
func (s *Service) UpdateSettings(updated config.Settings) error {
	s.mu.Lock()
	updated.PeerID = s.settings.PeerID
	if strings.TrimSpace(updated.DisplayName) == "" {
		updated.DisplayName = s.settings.DisplayName
	}
	if strings.TrimSpace(updated.DownloadDir) == "" {
		updated.DownloadDir = s.settings.DownloadDir
	}
	if updated.ListenPort <= 0 {
		updated.ListenPort = s.settings.ListenPort
	}
	if updated.DiscoveryPort < 0 {
		updated.DiscoveryPort = s.settings.DiscoveryPort
	}
	if strings.TrimSpace(updated.StatusText) == "" {
		updated.StatusText = s.settings.StatusText
	}
	prevAutostart := s.settings.LaunchAtLogin
	s.settings = updated
	disc := s.discovery
	s.mu.Unlock()

	if prevAutostart != updated.LaunchAtLogin {
		_ = autostart.SetEnabled(updated.LaunchAtLogin)
	}
	if err := config.Save(s.dataDir, updated); err != nil {
		return err
	}
	s.node.UpdateDisplayName(updated.DisplayName)
	if disc != nil {
		disc.UpdateDisplayName(updated.DisplayName)
		disc.UpdateStatusText(updated.StatusText)
	}
	s.transferMgr.UpdateConfig(updated.DownloadDir, updated.MaxAutoDownloadMB)
	s.ensureSelfPeer()
	s.emitSidebarAndUnread()
	return nil
}

func localLANIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok {
				if ip4 := ipNet.IP.To4(); ip4 != nil {
					return ip4.String()
				}
			}
		}
	}
	return "127.0.0.1"
}

func (s *Service) ensureSelfPeer() {
	s.mu.Lock()
	st := s.settings
	port := s.boundPort
	s.mu.Unlock()
	if port <= 0 {
		port = st.ListenPort
	}
	_ = s.db.UpsertPeer(storage.Peer{
		PeerID:      st.PeerID,
		DisplayName: st.DisplayName,
		StatusText:  st.StatusText,
		IP:          localLANIP(),
		Port:        port,
		Online:      true,
		LastSeen:    time.Now().Unix(),
	})
}

// RegisterOfflinePeerForTest inserts a known offline peer (helper for tests/diagnostics).
func (s *Service) RegisterOfflinePeerForTest(peerID, name, ip string, port int) error {
	return s.db.UpsertPeer(storage.Peer{
		PeerID:      peerID,
		DisplayName: name,
		IP:          ip,
		Port:        port,
		Online:      false,
		LastSeen:    time.Now().Unix(),
	})
}

func (s *Service) emitToast(kind, title, body, chatID string) {
	s.emit("notify:toast", ToastEvent{Kind: kind, Title: title, Body: body, ChatID: chatID})
}

func (s *Service) emitSidebarAndUnread() {
	items, err := s.GetSidebarItems()
	if err != nil {
		return
	}
	s.emit("peer:updated", items)
	totalUnread := 0
	for _, it := range items {
		totalUnread += it.UnreadCount
	}
	s.mu.Lock()
	cb := s.onUnread
	s.mu.Unlock()
	if cb != nil {
		cb(totalUnread)
	}
}

func (s *Service) maybeDesktopNotify(title, body string) {
	s.mu.Lock()
	focused := s.windowFocused
	sound := s.settings.NotifySound
	soundPath := s.settings.NotifySoundPath
	disabled := s.DisableOSNotifications
	s.mu.Unlock()
	if disabled || focused {
		return
	}
	go notify.DesktopWithSound(title, body, sound, soundPath)
}

func (s *Service) onPeerDiscovered(dp discovery.DiscoveredPeer) {
	snap := peerSnapshot{
		DisplayName: dp.DisplayName,
		StatusText:  dp.StatusText,
		IP:          dp.IP,
		Port:        dp.Port,
		Online:      true,
	}
	s.mu.Lock()
	prev, known := s.peerState[dp.PeerID]
	changed := !known || prev != snap
	if changed {
		s.peerState[dp.PeerID] = snap
	}
	s.mu.Unlock()

	if !changed {
		return
	}

	_ = s.db.UpsertPeer(storage.Peer{
		PeerID:      dp.PeerID,
		DisplayName: dp.DisplayName,
		StatusText:  dp.StatusText,
		IP:          dp.IP,
		Port:        dp.Port,
		Online:      true,
		LastSeen:    dp.SeenAt.Unix(),
	})
	s.emitSidebarAndUnread()
	if !known || !prev.Online {
		go s.flushOutbox(dp.PeerID)
	}
}

func (s *Service) onPeerBye(peerID string) {
	s.mu.Lock()
	if snap, ok := s.peerState[peerID]; ok {
		snap.Online = false
		s.peerState[peerID] = snap
	}
	s.mu.Unlock()
	_ = s.db.SetPeerOnline(peerID, false, time.Now().Unix())
	s.emitSidebarAndUnread()
}

func (s *Service) onPeerTimeout(peerID string) {
	s.mu.Lock()
	if snap, ok := s.peerState[peerID]; ok {
		snap.Online = false
		s.peerState[peerID] = snap
	}
	s.mu.Unlock()
	_ = s.db.SetPeerOnline(peerID, false, time.Now().Unix())
	s.emitSidebarAndUnread()
}

// OnPeerHandshake implements transport.Handler.
func (s *Service) OnPeerHandshake(peerID, displayName, ip string, port int, fp string) {
	now := time.Now()
	s.mu.Lock()
	s.peerState[peerID] = peerSnapshot{
		DisplayName: displayName,
		IP:          ip,
		Port:        port,
		Online:      true,
	}
	s.mu.Unlock()
	_ = s.db.UpsertPeer(storage.Peer{
		PeerID:          peerID,
		DisplayName:     displayName,
		IP:              ip,
		Port:            port,
		Online:          true,
		LastSeen:        now.Unix(),
		CertFingerprint: fp,
	})
	s.mu.Lock()
	disc := s.discovery
	s.mu.Unlock()
	if disc != nil {
		disc.RecordSeen(peerID, now)
	}
	s.emitSidebarAndUnread()
	go s.flushOutbox(peerID)
}

// AddPeerByIP connects manually to ip[:port], verifies TOFU TLS, saves the peer, and flushes outbox.
func (s *Service) AddPeerByIP(ip string, port int) (storage.Peer, error) {
	host := strings.TrimSpace(ip)
	if strings.Contains(host, ":") {
		h, pStr, err := net.SplitHostPort(host)
		if err == nil {
			host = h
			if parsed, pErr := strconv.Atoi(pStr); pErr == nil && parsed > 0 {
				port = parsed
			}
		}
	}
	if port <= 0 {
		port = 24261
	}
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	peer, err := s.node.DialManualIP(ctx, host, port)
	if err != nil {
		return storage.Peer{}, err
	}
	s.emitSidebarAndUnread()
	go s.flushOutbox(peer.PeerID)
	return peer, nil
}

// GetSidebarItems returns all known peers (online + offline) and LAN groups, pinned first then alphabetical.
func (s *Service) GetSidebarItems() ([]SidebarItem, error) {
	peers, err := s.db.ListPeers()
	if err != nil {
		return nil, err
	}
	groups, err := s.db.ListGroups()
	if err != nil {
		return nil, err
	}
	myID := s.GetSelf().PeerID
	items := make([]SidebarItem, 0, len(peers)+len(groups))
	for _, p := range peers {
		effName := p.DisplayName
		if p.CustomName != "" {
			effName = p.CustomName
		}
		items = append(items, SidebarItem{
			ID:            p.PeerID,
			Name:          effName,
			DisplayName:   p.DisplayName,
			CustomName:    p.CustomName,
			StatusText:    p.StatusText,
			Kind:          "dm",
			Online:        p.Online || p.PeerID == myID,
			Pinned:        p.Pinned,
			Muted:         p.Muted,
			IP:            p.IP,
			Port:          p.Port,
			LastSeen:      p.LastSeen,
			UnreadCount:   p.UnreadCount,
			LastMessage:     p.LastMessage,
			LastMessageAt:   p.LastMessageAt,
			CertFingerprint: p.CertFingerprint,
			IsSelf:          p.PeerID == myID,
		})
	}
	for _, g := range groups {
		items = append(items, SidebarItem{
			ID:            g.GroupID,
			Name:          g.Name,
			DisplayName:   g.Name,
			Kind:          "group",
			Online:        true,
			Pinned:        g.Pinned,
			Muted:         g.Muted,
			LastSeen:      g.UpdatedAt,
			UnreadCount:   g.UnreadCount,
			LastMessage:   g.LastMessage,
			LastMessageAt: g.LastMessageAt,
			MemberIDs:     g.MemberIDs,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Pinned != items[j].Pinned {
			return items[i].Pinned
		}
		if items[i].LastMessageAt != items[j].LastMessageAt {
			return items[i].LastMessageAt > items[j].LastMessageAt
		}
		ni := strings.ToLower(items[i].Name)
		nj := strings.ToLower(items[j].Name)
		if ni != nj {
			return ni < nj
		}
		return items[i].ID < items[j].ID
	})
	return items, nil
}

// TogglePin pins or unpins a peer or group.
func (s *Service) TogglePin(chatID, kind string) error {
	if kind == "group" {
		g, err := s.db.GetGroup(chatID)
		if err != nil {
			return err
		}
		if err := s.db.SetGroupPinned(chatID, !g.Pinned); err != nil {
			return err
		}
	} else {
		p, err := s.db.GetPeer(chatID)
		if err != nil {
			return err
		}
		if err := s.db.SetPeerPinned(chatID, !p.Pinned); err != nil {
			return err
		}
	}
	s.emitSidebarAndUnread()
	return nil
}

// GetMessages returns the most recent messages with transfer metadata and reactions for chatID.
func (s *Service) GetMessages(chatID string) ([]MessageView, error) {
	return s.GetMessagesPage(chatID, 80, 0)
}

// GetMessagesPage returns paginated chronological messages for chatID.
func (s *Service) GetMessagesPage(chatID string, limit, offset int) ([]MessageView, error) {
	if limit <= 0 {
		limit = 80
	}
	if offset < 0 {
		offset = 0
	}
	msgs, err := s.db.ListMessages(chatID, limit, offset)
	if err != nil {
		return nil, err
	}
	trMap, err := s.db.ListTransfersForChat(chatID)
	if err != nil {
		return nil, err
	}
	rxMap, err := s.db.ListReactionsForChat(chatID)
	if err != nil {
		return nil, err
	}
	out := make([]MessageView, len(msgs))
	for i, m := range msgs {
		out[i].Message = m
		if m.TransferID != "" {
			if tr, ok := trMap[m.TransferID]; ok {
				trCopy := tr
				out[i].Transfer = &trCopy
			}
		}
		if rxs, ok := rxMap[m.ID]; ok {
			out[i].Reactions = rxs
		}
	}
	return out, nil
}

// FreeMemory hints Go runtime to release unused heap memory when hiding to tray.
func (s *Service) FreeMemory() {
	go debug.FreeOSMemory()
}

// CreateGroup creates a persistent LAN group and syncs membership to all online/offline members.
func (s *Service) CreateGroup(name string, memberIDs []string) (storage.Group, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return storage.Group{}, errors.New("group name is required")
	}
	myID := s.GetSelf().PeerID
	seen := map[string]bool{myID: true}
	members := []string{myID}
	for _, id := range memberIDs {
		if id != "" && !seen[id] {
			seen[id] = true
			members = append(members, id)
		}
	}
	now := time.Now().Unix()
	g := storage.Group{
		GroupID:   "grp-" + uuid.NewString(),
		Name:      name,
		Version:   1,
		MemberIDs: members,
		UpdatedAt: now,
	}
	if err := s.db.UpsertGroup(g); err != nil {
		return storage.Group{}, err
	}

	syncPayload, _ := json.Marshal(protocol.GroupSyncPayload{
		GroupID:   g.GroupID,
		Name:      g.Name,
		MemberIDs: g.MemberIDs,
		Version:   g.Version,
		UpdatedAt: g.UpdatedAt,
	})
	for _, targetID := range members {
		if targetID == myID {
			continue
		}
		env := protocol.Envelope{
			Type:       protocol.TypeGroupSync,
			ID:         uuid.NewString(),
			FromPeerID: myID,
			ToPeerID:   targetID,
			GroupID:    g.GroupID,
			Timestamp:  now,
			Payload:    syncPayload,
		}
		_ = s.sendOrQueueEnvelope(targetID, "", env, "")
	}
	s.emitSidebarAndUnread()
	return g, nil
}

// UpdateGroup renames a group or updates its members and syncs the new version to members.
func (s *Service) UpdateGroup(groupID, name string, memberIDs []string) (storage.Group, error) {
	existing, err := s.db.GetGroup(groupID)
	if err != nil {
		return storage.Group{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return storage.Group{}, errors.New("group name is required")
	}
	myID := s.GetSelf().PeerID
	seen := map[string]bool{myID: true}
	members := []string{myID}
	for _, id := range memberIDs {
		if id != "" && !seen[id] {
			seen[id] = true
			members = append(members, id)
		}
	}
	now := time.Now().Unix()
	g := storage.Group{
		GroupID:   groupID,
		Name:      name,
		Pinned:    existing.Pinned,
		Muted:     existing.Muted,
		Version:   existing.Version + 1,
		MemberIDs: members,
		UpdatedAt: now,
	}
	if err := s.db.UpsertGroup(g); err != nil {
		return storage.Group{}, err
	}

	syncPayload, _ := json.Marshal(protocol.GroupSyncPayload{
		GroupID:   g.GroupID,
		Name:      g.Name,
		MemberIDs: g.MemberIDs,
		Version:   g.Version,
		UpdatedAt: g.UpdatedAt,
	})
	notifyTargets := map[string]bool{}
	for _, id := range existing.MemberIDs {
		if id != myID {
			notifyTargets[id] = true
		}
	}
	for _, id := range members {
		if id != myID {
			notifyTargets[id] = true
		}
	}
	for targetID := range notifyTargets {
		env := protocol.Envelope{
			Type:       protocol.TypeGroupSync,
			ID:         uuid.NewString(),
			FromPeerID: myID,
			ToPeerID:   targetID,
			GroupID:    g.GroupID,
			Timestamp:  now,
			Payload:    syncPayload,
		}
		_ = s.sendOrQueueEnvelope(targetID, "", env, "")
	}
	s.emitSidebarAndUnread()
	return g, nil
}

// LeaveGroup removes the local user from the group, syncs remaining members, and deletes local group history.
func (s *Service) LeaveGroup(groupID string) error {
	existing, err := s.db.GetGroup(groupID)
	if err != nil {
		return err
	}
	myID := s.GetSelf().PeerID
	var remaining []string
	for _, id := range existing.MemberIDs {
		if id != myID {
			remaining = append(remaining, id)
		}
	}
	now := time.Now().Unix()
	syncPayload, _ := json.Marshal(protocol.GroupSyncPayload{
		GroupID:   existing.GroupID,
		Name:      existing.Name,
		MemberIDs: remaining,
		Version:   existing.Version + 1,
		UpdatedAt: now,
	})
	for _, targetID := range remaining {
		env := protocol.Envelope{
			Type:       protocol.TypeGroupSync,
			ID:         uuid.NewString(),
			FromPeerID: myID,
			ToPeerID:   targetID,
			GroupID:    existing.GroupID,
			Timestamp:  now,
			Payload:    syncPayload,
		}
		_ = s.sendOrQueueEnvelope(targetID, "", env, "")
	}
	if err := s.db.DeleteGroup(groupID); err != nil {
		return err
	}
	s.emitSidebarAndUnread()
	return nil
}

// RemovePeer deletes a peer and its local DM history.
func (s *Service) RemovePeer(peerID string) error {
	if peerID == s.GetSelf().PeerID {
		return errors.New("cannot remove self")
	}
	if err := s.db.DeletePeer(peerID); err != nil {
		return err
	}
	s.emitSidebarAndUnread()
	return nil
}

// ResetPeerFingerprint clears a peer's pinned TOFU TLS fingerprint so it can re-verify on next connect.
func (s *Service) ResetPeerFingerprint(peerID string) error {
	if err := s.db.SetPeerFingerprint(peerID, ""); err != nil {
		return err
	}
	s.emitSidebarAndUnread()
	return nil
}

// SendMessage sends a 1-on-1 or group text message, queuing locally if recipient(s) are offline.
func (s *Service) SendMessage(chatID, body, replyToID string) (storage.Message, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return storage.Message{}, errors.New("empty message")
	}
	myID := s.GetSelf().PeerID
	now := time.Now().Unix()
	msgID := uuid.NewString()

	var replyPreview string
	if replyToID != "" {
		if m, err := s.db.GetMessage(replyToID); err == nil {
			replyPreview = m.Body
			if len(replyPreview) > 80 {
				replyPreview = replyPreview[:80] + "..."
			}
		}
	}

	chatType := "dm"
	var targets []string
	if strings.HasPrefix(chatID, "grp-") {
		g, err := s.db.GetGroup(chatID)
		if err != nil {
			return storage.Message{}, err
		}
		chatType = "group"
		for _, m := range g.MemberIDs {
			if m != myID {
				targets = append(targets, m)
			}
		}
	} else {
		targets = []string{chatID}
	}

	msg := storage.Message{
		ID:           msgID,
		ChatID:       chatID,
		ChatType:     chatType,
		SenderID:     myID,
		Body:         body,
		ReplyToID:    replyToID,
		ReplyPreview: replyPreview,
		Status:       "queued",
		IsOutgoing:   true,
		IsRead:       true,
		CreatedAt:    now,
	}
	if err := s.db.SaveMessage(msg); err != nil {
		return storage.Message{}, err
	}

	if chatID == myID {
		msg.Status = "read"
		_ = s.db.UpdateMessageStatus(msgID, "read")
		s.emit("message:new", MessageView{Message: msg})
		s.emitSidebarAndUnread()
		return msg, nil
	}

	payload, _ := json.Marshal(protocol.TextPayload{
		Body:         body,
		ReplyToID:    replyToID,
		ReplyPreview: replyPreview,
	})

	anyQueued := false
	anySent := false
	for _, targetID := range targets {
		groupID := ""
		if chatType == "group" {
			groupID = chatID
		}
		env := protocol.Envelope{
			Type:       protocol.TypeText,
			ID:         msgID,
			FromPeerID: myID,
			ToPeerID:   targetID,
			GroupID:    groupID,
			Timestamp:  now,
			Payload:    payload,
		}
		sentNow, err := s.dispatchEnvelope(targetID, groupID, env)
		if err == nil && sentNow {
			anySent = true
		} else {
			anyQueued = true
		}
	}

	if anySent && !anyQueued {
		msg.Status = "sent"
		_ = s.db.UpdateMessageStatus(msgID, "sent")
	} else if anyQueued {
		msg.Status = "queued"
		s.emitToast("queued", "Queued", "Queued for delivery", chatID)
	}
	s.emit("message:new", MessageView{Message: msg})
	s.emitSidebarAndUnread()
	return msg, nil
}

// SendBroadcast sends the same text and/or files to multiple peers into their respective 1-on-1 chats.
func (s *Service) SendBroadcast(peerIDs []string, body string, filePaths []string) error {
	for _, pid := range peerIDs {
		if strings.TrimSpace(body) != "" {
			if _, err := s.SendMessage(pid, body, ""); err != nil {
				return err
			}
		}
		if len(filePaths) > 0 {
			if _, err := s.SendFiles(pid, filePaths); err != nil {
				return err
			}
		}
	}
	return nil
}

// SendFiles stages and sends (or queues if offline) files/folders to a peer or group.
func (s *Service) SendFiles(chatID string, paths []string) ([]storage.TransferRecord, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	myID := s.GetSelf().PeerID
	outboxDir := filepath.Join(s.dataDir, "outbox")

	chatType := "dm"
	var targets []string
	var groupID string
	if strings.HasPrefix(chatID, "grp-") {
		g, err := s.db.GetGroup(chatID)
		if err != nil {
			return nil, err
		}
		chatType = "group"
		groupID = chatID
		for _, m := range g.MemberIDs {
			if m != myID {
				targets = append(targets, m)
			}
		}
	} else {
		targets = []string{chatID}
	}

	var records []storage.TransferRecord
	for _, src := range paths {
		trID := uuid.NewString()
		msgID := uuid.NewString()
		now := time.Now().Unix()

		if chatID == myID {
			info, err := os.Stat(src)
			if err != nil {
				return records, err
			}
			baseName := filepath.Base(src)
			mimeType := "application/x-tar"
			if !info.IsDir() {
				mimeType = mime.TypeByExtension(filepath.Ext(baseName))
				if mimeType == "" {
					mimeType = "application/octet-stream"
				}
			}
			tr := storage.TransferRecord{
				TransferID: trID,
				ChatID:     chatID,
				FileName:   baseName,
				Size:       info.Size(),
				IsFolder:   info.IsDir(),
				MimeType:   mimeType,
				LocalPath:  src,
				Status:     "done",
				IsOutgoing: true,
				CreatedAt:  now,
			}
			_ = s.db.SaveTransferRecord(tr)
			msg := storage.Message{
				ID:         msgID,
				ChatID:     chatID,
				ChatType:   "dm",
				SenderID:   myID,
				Body:       baseName,
				Status:     "read",
				TransferID: trID,
				IsOutgoing: true,
				IsRead:     true,
				CreatedAt:  now,
			}
			_ = s.db.SaveMessage(msg)
			s.emit("message:new", MessageView{Message: msg, Transfer: &tr})
			records = append(records, tr)
			continue
		}

		stagedPath, isFolder, size, shaHex, err := transfer.StagePayload(outboxDir, trID, src)
		if err != nil {
			return records, err
		}
		baseName := filepath.Base(src)
		mimeType := "application/x-tar"
		if !isFolder {
			mimeType = mime.TypeByExtension(filepath.Ext(baseName))
			if mimeType == "" {
				mimeType = "application/octet-stream"
			}
		}

		tr := storage.TransferRecord{
			TransferID:  trID,
			ChatID:      chatID,
			FileName:    baseName,
			Size:        size,
			IsFolder:    isFolder,
			MimeType:    mimeType,
			SHA256:      shaHex,
			LocalPath:   src,
			Status:      "queued",
			IsOutgoing:  true,
			WarningExec: transfer.IsExecutableExt(baseName),
			CreatedAt:   now,
		}
		if err := s.db.SaveTransferRecord(tr); err != nil {
			_ = transfer.CleanupStaged(stagedPath)
			return records, err
		}

		msg := storage.Message{
			ID:         msgID,
			ChatID:     chatID,
			ChatType:   chatType,
			SenderID:   myID,
			Body:       baseName,
			Status:     "queued",
			TransferID: trID,
			IsOutgoing: true,
			IsRead:     true,
			CreatedAt:  now,
		}
		_ = s.db.SaveMessage(msg)

		offer := protocol.FileOfferPayload{
			TransferID: trID,
			MessageID:  msgID,
			GroupID:    groupID,
			FileName:   baseName,
			RelPath:    baseName,
			Size:       size,
			IsFolder:   isFolder,
			MimeType:   mimeType,
			SHA256:     shaHex,
		}
		offerJSON, _ := json.Marshal(offer)

		for _, targetID := range targets {
			_ = s.db.EnqueueOutbox(storage.OutboxItem{
				TargetPeerID: targetID,
				GroupID:      groupID,
				MsgType:      protocol.TypeFileOffer,
				PayloadJSON:  string(offerJSON),
				StagedPath:   stagedPath,
				TransferID:   trID,
				CreatedAt:    now,
			})
		}
		s.emit("message:new", MessageView{Message: msg, Transfer: &tr})
		s.emitToast("queued", "File Queued", baseName+" ready to send", chatID)
		records = append(records, tr)

		for _, targetID := range targets {
			go s.flushOutbox(targetID)
		}
	}
	s.emitSidebarAndUnread()
	return records, nil
}

// CancelTransfer cancels an active or queued transfer.
func (s *Service) CancelTransfer(transferID string) error {
	s.transferMgr.Cancel(transferID)
	_ = s.db.DeleteOutboxByTransfer(transferID)
	if tr, err := s.db.GetTransferRecord(transferID); err == nil {
		tr.Status = "canceled"
		_ = s.db.SaveTransferRecord(tr)
		s.emit("transfer:progress", transfer.ProgressEvent{
			TransferID: transferID,
			ChatID:     tr.ChatID,
			FileName:   tr.FileName,
			Status:     "canceled",
		})
	}
	return nil
}

// MarkAsRead marks unread incoming messages in chatID as read and notifies sender(s).
func (s *Service) MarkAsRead(chatID string) error {
	ids, err := s.db.MarkChatRead(chatID)
	if err != nil || len(ids) == 0 {
		return err
	}
	s.emitSidebarAndUnread()

	s.mu.Lock()
	sendReceipts := s.settings.ReadReceipts
	myID := s.settings.PeerID
	s.mu.Unlock()
	if !sendReceipts || strings.HasPrefix(chatID, "grp-") {
		return nil
	}

	readBytes, _ := json.Marshal(protocol.ReadPayload{
		ChatID:     myID,
		MessageIDs: ids,
	})
	env := protocol.Envelope{
		Type:       protocol.TypeRead,
		ID:         uuid.NewString(),
		FromPeerID: myID,
		ToPeerID:   chatID,
		Timestamp:  time.Now().Unix(),
		Payload:    readBytes,
	}
	_, _ = s.dispatchEnvelope(chatID, "", env)
	return nil
}

// SendTyping sends a live typing indicator to a peer.
func (s *Service) SendTyping(chatID string, isTyping bool) {
	if strings.HasPrefix(chatID, "grp-") {
		return
	}
	peer, err := s.db.GetPeer(chatID)
	if err != nil || !peer.Online || peer.IP == "" || peer.Port <= 0 {
		return
	}
	myID := s.GetSelf().PeerID
	tb, _ := json.Marshal(protocol.TypingPayload{ChatID: myID, IsTyping: isTyping})
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		_ = s.node.Send(ctx, peer.IP, peer.Port, peer.PeerID, protocol.Envelope{
			Type:       protocol.TypeTyping,
			ID:         uuid.NewString(),
			FromPeerID: myID,
			ToPeerID:   peer.PeerID,
			Timestamp:  time.Now().Unix(),
			Payload:    tb,
		})
	}()
}

func (s *Service) sendOrQueueEnvelope(targetPeerID, groupID string, env protocol.Envelope, stagedPath string) error {
	_, err := s.dispatchEnvelope(targetPeerID, groupID, env)
	return err
}

func (s *Service) dispatchEnvelope(targetPeerID, groupID string, env protocol.Envelope) (bool, error) {
	peer, err := s.db.GetPeer(targetPeerID)
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if err == nil && peer.Online && peer.IP != "" && peer.Port > 0 {
		if sendErr := s.node.Send(ctx, peer.IP, peer.Port, peer.PeerID, env); sendErr == nil {
			return true, nil
		}
	}
	rawEnv, _ := json.Marshal(env)
	if err := s.db.EnqueueOutbox(storage.OutboxItem{
		TargetPeerID: targetPeerID,
		GroupID:      groupID,
		MsgType:      env.Type,
		PayloadJSON:  string(rawEnv),
		CreatedAt:    time.Now().Unix(),
	}); err != nil {
		return false, err
	}
	return false, nil
}

func (s *Service) flushOutbox(peerID string) {
	s.mu.Lock()
	if s.flushing[peerID] {
		s.mu.Unlock()
		return
	}
	s.flushing[peerID] = true
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	myID := s.settings.PeerID
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.flushing, peerID)
		s.mu.Unlock()
	}()

	peer, err := s.db.GetPeer(peerID)
	if err != nil || !peer.Online || peer.IP == "" || peer.Port <= 0 {
		return
	}
	items, err := s.db.ListOutboxForPeer(peerID)
	if err != nil || len(items) == 0 {
		return
	}

	for _, it := range items {
		switch it.MsgType {
		case protocol.TypeFileOffer:
			var offer protocol.FileOfferPayload
			if err := json.Unmarshal([]byte(it.PayloadJSON), &offer); err != nil {
				_ = s.db.DeleteOutbox(it.ID)
				continue
			}
			chatID := peerID
			if offer.GroupID != "" {
				chatID = offer.GroupID
			}
			sendFn := func(env protocol.Envelope) error {
				return s.node.Send(ctx, peer.IP, peer.Port, peer.PeerID, env)
			}
			if err := s.transferMgr.StreamStaged(ctx, chatID, it.StagedPath, offer, sendFn, myID, peerID); err != nil {
				return
			}
			_ = s.db.DeleteOutbox(it.ID)
			if cnt, err := s.db.CountOutboxByStagedPath(it.StagedPath); err == nil && cnt == 0 {
				_ = transfer.CleanupStaged(it.StagedPath)
			}
			if tr, err := s.db.GetTransferRecord(offer.TransferID); err == nil {
				tr.Status = "done"
				_ = s.db.SaveTransferRecord(tr)
			}
			if offer.MessageID != "" {
				_ = s.db.UpdateMessageStatus(offer.MessageID, "sent")
				s.emit("message:status", map[string]string{"id": offer.MessageID, "status": "sent", "chat_id": chatID})
			}
			s.emitToast("sent", "File Sent", offer.FileName+" sent to "+peer.DisplayName, chatID)

		default:
			var env protocol.Envelope
			if err := json.Unmarshal([]byte(it.PayloadJSON), &env); err != nil {
				_ = s.db.DeleteOutbox(it.ID)
				continue
			}
			if err := s.node.Send(ctx, peer.IP, peer.Port, peer.PeerID, env); err != nil {
				return
			}
			_ = s.db.DeleteOutbox(it.ID)
			if env.Type == protocol.TypeText {
				chatID := peerID
				if env.GroupID != "" {
					chatID = env.GroupID
				}
				_ = s.db.UpdateMessageStatus(env.ID, "sent")
				s.emit("message:status", map[string]string{"id": env.ID, "status": "sent", "chat_id": chatID})
				s.emitToast("sent", "Delivered from Queue", "Queued message sent to "+peer.DisplayName, chatID)
			}
		}
	}
}

// OnEnvelope implements transport.Handler for incoming protocol envelopes.
func (s *Service) OnEnvelope(peerID, _ string, env protocol.Envelope) {
	now := time.Now()
	wasOffline := false
	senderName := peerID
	if p, err := s.db.GetPeer(peerID); err == nil {
		if name := strings.TrimSpace(p.CustomName); name != "" {
			senderName = name
		} else if p.DisplayName != "" {
			senderName = p.DisplayName
		}
		wasOffline = !p.Online
	}
	// Any authenticated frame proves the peer is reachable right now, even if
	// UDP auto-discovery is unavailable (e.g. manual IP or blocked broadcasts).
	_ = s.db.SetPeerOnline(peerID, true, now.Unix())
	s.mu.Lock()
	disc := s.discovery
	s.mu.Unlock()
	if disc != nil {
		disc.RecordSeen(peerID, now)
	}
	if wasOffline {
		s.emitSidebarAndUnread()
		go s.flushOutbox(peerID)
	}

	chatID := peerID
	chatType := "dm"
	if env.GroupID != "" {
		chatID = env.GroupID
		chatType = "group"
	}

	switch env.Type {
	case protocol.TypeText:
		var tp protocol.TextPayload
		if err := json.Unmarshal(env.Payload, &tp); err != nil {
			return
		}
		msg := storage.Message{
			ID:           env.ID,
			ChatID:       chatID,
			ChatType:     chatType,
			SenderID:     peerID,
			Body:         tp.Body,
			ReplyToID:    tp.ReplyToID,
			ReplyPreview: tp.ReplyPreview,
			Status:       "delivered",
			IsOutgoing:   false,
			IsRead:       false,
			CreatedAt:    env.Timestamp,
		}
		_ = s.db.SaveMessage(msg)
		s.emit("message:new", MessageView{Message: msg})
		s.emitSidebarAndUnread()
		if !s.isChatMuted(chatID) {
			s.emitToast("received", senderName, tp.Body, chatID)
			s.maybeDesktopNotify(senderName, tp.Body)
		}
		s.sendAck(peerID, env.ID, "delivered")

	case protocol.TypeAck:
		var ap protocol.AckPayload
		if err := json.Unmarshal(env.Payload, &ap); err != nil {
			return
		}
		_ = s.db.UpdateMessageStatus(ap.MessageID, ap.Status)
		s.emit("message:status", map[string]string{"id": ap.MessageID, "status": ap.Status, "chat_id": chatID})
		s.emitToast("delivered", "Delivered", "Message delivered to "+senderName, chatID)

	case protocol.TypeRead:
		var rp protocol.ReadPayload
		if err := json.Unmarshal(env.Payload, &rp); err != nil {
			return
		}
		for _, id := range rp.MessageIDs {
			_ = s.db.UpdateMessageStatus(id, "read")
			s.emit("message:status", map[string]string{"id": id, "status": "read", "chat_id": peerID})
		}
		s.mu.Lock()
		notifyRead := s.settings.NotifyOnRead
		s.mu.Unlock()
		if notifyRead && len(rp.MessageIDs) > 0 {
			s.emitToast("read", "Message Opened", senderName+" opened your message", peerID)
		}

	case protocol.TypeTyping:
		var tp protocol.TypingPayload
		if err := json.Unmarshal(env.Payload, &tp); err != nil {
			return
		}
		s.emit("typing:update", map[string]any{"chat_id": peerID, "is_typing": tp.IsTyping})

	case protocol.TypeGroupSync:
		var gs protocol.GroupSyncPayload
		if err := json.Unmarshal(env.Payload, &gs); err != nil {
			return
		}
		_ = s.db.UpsertGroup(storage.Group{
			GroupID:   gs.GroupID,
			Name:      gs.Name,
			Version:   gs.Version,
			MemberIDs: gs.MemberIDs,
			UpdatedAt: gs.UpdatedAt,
		})
		s.emitSidebarAndUnread()

	case protocol.TypeFileOffer:
		var offer protocol.FileOfferPayload
		if err := json.Unmarshal(env.Payload, &offer); err != nil {
			return
		}
		if _, err := s.transferMgr.PrepareIncoming(offer, peerID, senderName); err != nil {
			s.emitToast("error", "Auto-Download Skipped", fmt.Sprintf("%s: %v", offer.FileName, err), chatID)
			return
		}
		tr := storage.TransferRecord{
			TransferID:  offer.TransferID,
			ChatID:      chatID,
			FileName:    offer.FileName,
			Size:        offer.Size,
			IsFolder:    offer.IsFolder,
			MimeType:    offer.MimeType,
			SHA256:      offer.SHA256,
			Status:      "receiving",
			IsOutgoing:  false,
			WarningExec: transfer.IsExecutableExt(offer.FileName),
			CreatedAt:   time.Now().Unix(),
		}
		_ = s.db.SaveTransferRecord(tr)
		msgID := offer.MessageID
		if msgID == "" {
			msgID = offer.TransferID
		}
		msg := storage.Message{
			ID:         msgID,
			ChatID:     chatID,
			ChatType:   chatType,
			SenderID:   peerID,
			Body:       offer.FileName,
			Status:     "delivered",
			TransferID: offer.TransferID,
			IsOutgoing: false,
			IsRead:     false,
			CreatedAt:  time.Now().Unix(),
		}
		_ = s.db.SaveMessage(msg)
		s.emit("message:new", MessageView{Message: msg, Transfer: &tr})
		s.emitSidebarAndUnread()

	case protocol.TypeFileChunk:
		var ch protocol.FileChunkPayload
		if err := json.Unmarshal(env.Payload, &ch); err != nil {
			return
		}
		if sess := s.transferMgr.GetIncoming(ch.TransferID); sess != nil {
			_ = sess.WriteChunk(ch.Seq, ch.Data)
		}

	case protocol.TypeFileDone:
		var fd protocol.FileDonePayload
		if err := json.Unmarshal(env.Payload, &fd); err != nil {
			return
		}
		sess := s.transferMgr.GetIncoming(fd.TransferID)
		if sess == nil {
			return
		}
		savedPath, err := sess.Finalize()
		tr, trErr := s.db.GetTransferRecord(fd.TransferID)
		if trErr == nil {
			if err != nil {
				tr.Status = "failed"
			} else {
				tr.Status = "done"
				tr.LocalPath = savedPath
			}
			_ = s.db.SaveTransferRecord(tr)
		}
		if err == nil {
			if !s.isChatMuted(chatID) {
				s.emitToast("received", "Downloaded", tr.FileName+" saved to "+filepath.Dir(savedPath), chatID)
				s.maybeDesktopNotify(senderName, "Received file: "+tr.FileName)
			}
			s.emit("message:status", map[string]any{"transfer_id": tr.TransferID, "local_path": savedPath, "chat_id": chatID})
		}

	case protocol.TypeReaction:
		var rp protocol.ReactionPayload
		if err := json.Unmarshal(env.Payload, &rp); err != nil {
			return
		}
		targetChat := chatID
		if env.GroupID != "" {
			targetChat = env.GroupID
		}
		_ = s.db.SetReactionExplicit(rp.MessageID, peerID, rp.Emoji, rp.Remove)
		s.emit("message:status", map[string]string{"id": rp.MessageID, "chat_id": targetChat})

	case protocol.TypeDeleteMsg:
		var dp protocol.DeleteMsgPayload
		if err := json.Unmarshal(env.Payload, &dp); err != nil {
			return
		}
		if msg, err := s.db.GetMessage(dp.MessageID); err == nil && msg.SenderID == peerID {
			_ = s.db.MarkMessageDeleted(dp.MessageID)
			s.emit("message:status", map[string]string{"id": dp.MessageID, "chat_id": msg.ChatID})
			s.emitSidebarAndUnread()
		}

	case protocol.TypeEditMsg:
		var ep protocol.EditMsgPayload
		if err := json.Unmarshal(env.Payload, &ep); err != nil {
			return
		}
		newBody := strings.TrimSpace(ep.Body)
		if newBody == "" {
			return
		}
		if msg, err := s.db.GetMessage(ep.MessageID); err == nil && msg.SenderID == peerID && !msg.IsDeleted {
			_ = s.db.EditMessageBody(ep.MessageID, newBody)
			s.emit("message:status", map[string]string{"id": ep.MessageID, "chat_id": msg.ChatID})
			s.emitSidebarAndUnread()
		}

	case protocol.TypeFileCancel:
		var fc protocol.FileCancelPayload
		if err := json.Unmarshal(env.Payload, &fc); err != nil {
			return
		}
		if sess := s.transferMgr.GetIncoming(fc.TransferID); sess != nil {
			sess.Abort()
		}
		if tr, err := s.db.GetTransferRecord(fc.TransferID); err == nil {
			tr.Status = "canceled"
			_ = s.db.SaveTransferRecord(tr)
		}
	}
}

func (s *Service) sendAck(peerID, msgID, status string) {
	peer, err := s.db.GetPeer(peerID)
	if err != nil || !peer.Online || peer.IP == "" || peer.Port <= 0 {
		return
	}
	myID := s.GetSelf().PeerID
	ab, _ := json.Marshal(protocol.AckPayload{MessageID: msgID, Status: status})
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		_ = s.node.Send(ctx, peer.IP, peer.Port, peer.PeerID, protocol.Envelope{
			Type:       protocol.TypeAck,
			ID:         uuid.NewString(),
			FromPeerID: myID,
			ToPeerID:   peerID,
			Timestamp:  time.Now().Unix(),
			Payload:    ab,
		})
	}()
}

// OpenPath opens a saved folder or reveals a downloaded file in the OS file explorer.
func (s *Service) OpenPath(target string) error {
	if strings.TrimSpace(target) == "" {
		target = s.GetSettings().DownloadDir
	}
	switch runtime.GOOS {
	case "windows":
		return exec.Command("explorer", "/select,", target).Start()
	case "darwin":
		return exec.Command("open", "-R", target).Start()
	default:
		return exec.Command("xdg-open", filepath.Dir(target)).Start()
	}
}

// GetImagePreviewDataURI returns a base64 data URI for an image transfer record.
func (s *Service) GetImagePreviewDataURI(transferID string) (string, error) {
	return s.GetMediaDataURI(transferID)
}

// GetMediaDataURI returns a base64 data URI for an image or voice-note audio transfer record (<= 20 MB).
func (s *Service) GetMediaDataURI(transferID string) (string, error) {
	tr, err := s.db.GetTransferRecord(transferID)
	if err != nil || strings.TrimSpace(tr.LocalPath) == "" {
		return "", errors.New("transfer file not found")
	}
	ext := strings.ToLower(filepath.Ext(tr.LocalPath))
	mimeMap := map[string]string{
		".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
		".gif": "image/gif", ".webp": "image/webp",
		".webm": "audio/webm", ".ogg": "audio/ogg", ".mp3": "audio/mpeg",
		".wav": "audio/wav", ".m4a": "audio/mp4",
	}
	mimeType, ok := mimeMap[ext]
	if !ok {
		return "", errors.New("not a previewable media file")
	}
	info, err := os.Stat(tr.LocalPath)
	if err != nil || info.Size() > 20*1024*1024 {
		return "", errors.New("media unavailable or too large for inline preview")
	}
	data, err := os.ReadFile(tr.LocalPath)
	if err != nil {
		return "", err
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// SendBytesAsFile saves pasted screenshot bytes or recorded voice-note audio and sends via SendFiles.
// Persists under sent_media so the sender's image preview, lightbox, copy, and forward keep working.
func (s *Service) SendBytesAsFile(chatID, fileName, base64Data string) ([]storage.TransferRecord, error) {
	raw, err := base64.StdEncoding.DecodeString(base64Data)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > 50*1024*1024 {
		return nil, errors.New("invalid payload size")
	}
	safeName := filepath.Base(strings.TrimSpace(fileName))
	if safeName == "" || safeName == "." || safeName == ".." {
		safeName = "clip.bin"
	}
	mediaDir := filepath.Join(s.dataDir, "sent_media", uuid.NewString())
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		return nil, err
	}
	mediaPath := filepath.Join(mediaDir, safeName)
	if err := os.WriteFile(mediaPath, raw, 0o644); err != nil {
		_ = os.RemoveAll(mediaDir)
		return nil, err
	}
	recs, err := s.SendFiles(chatID, []string{mediaPath})
	if err != nil {
		_ = os.RemoveAll(mediaDir)
		return nil, err
	}
	return recs, nil
}

func (s *Service) isChatMuted(chatID string) bool {
	if strings.HasPrefix(chatID, "grp-") {
		if g, err := s.db.GetGroup(chatID); err == nil {
			return g.Muted
		}
		return false
	}
	if p, err := s.db.GetPeer(chatID); err == nil {
		return p.Muted
	}
	return false
}

func (s *Service) chatTargets(chatID string) (targets []string, groupID string) {
	myID := s.GetSelf().PeerID
	if strings.HasPrefix(chatID, "grp-") {
		if g, err := s.db.GetGroup(chatID); err == nil {
			for _, m := range g.MemberIDs {
				if m != myID {
					targets = append(targets, m)
				}
			}
		}
		return targets, chatID
	}
	if chatID != myID {
		return []string{chatID}, ""
	}
	return nil, ""
}

// ReactToMessage toggles an emoji reaction locally and syncs to chat participant(s).
func (s *Service) ReactToMessage(chatID, msgID, emoji string) error {
	myID := s.GetSelf().PeerID
	if err := s.db.SetReaction(msgID, myID, emoji); err != nil {
		return err
	}
	removed := true
	if rxMap, err := s.db.ListReactionsForChat(chatID); err == nil {
		for _, r := range rxMap[msgID] {
			if r.PeerID == myID && r.Emoji == emoji {
				removed = false
				break
			}
		}
	}
	s.emit("message:status", map[string]string{"id": msgID, "chat_id": chatID})

	targets, groupID := s.chatTargets(chatID)
	pb, _ := json.Marshal(protocol.ReactionPayload{
		ChatID:    chatID,
		MessageID: msgID,
		Emoji:     emoji,
		Remove:    removed,
	})
	now := time.Now().Unix()
	for _, targetID := range targets {
		_ = s.sendOrQueueEnvelope(targetID, groupID, protocol.Envelope{
			Type:       protocol.TypeReaction,
			ID:         uuid.NewString(),
			FromPeerID: myID,
			ToPeerID:   targetID,
			GroupID:    groupID,
			Timestamp:  now,
			Payload:    pb,
		}, "")
	}
	return nil
}

// EditMessage updates an outgoing text message locally and syncs the edit to peers.
func (s *Service) EditMessage(chatID, msgID, newBody string) error {
	newBody = strings.TrimSpace(newBody)
	if newBody == "" {
		return errors.New("message body cannot be empty")
	}
	msg, err := s.db.GetMessage(msgID)
	if err != nil {
		return err
	}
	if !msg.IsOutgoing || msg.IsDeleted || msg.TransferID != "" {
		return errors.New("message cannot be edited")
	}
	if err := s.db.EditMessageBody(msgID, newBody); err != nil {
		return err
	}
	s.emit("message:status", map[string]string{"id": msgID, "chat_id": chatID})
	s.emitSidebarAndUnread()

	myID := s.GetSelf().PeerID
	if chatID == myID {
		return nil
	}
	targets, groupID := s.chatTargets(chatID)
	ebBytes, _ := json.Marshal(protocol.EditMsgPayload{ChatID: chatID, MessageID: msgID, Body: newBody})
	now := time.Now().Unix()
	for _, targetID := range targets {
		_ = s.sendOrQueueEnvelope(targetID, groupID, protocol.Envelope{
			Type:       protocol.TypeEditMsg,
			ID:         uuid.NewString(),
			FromPeerID: myID,
			ToPeerID:   targetID,
			GroupID:    groupID,
			Timestamp:  now,
			Payload:    ebBytes,
		}, "")
	}
	return nil
}

// DeleteMessage deletes a message locally and optionally sends a delete-for-everyone request.
func (s *Service) DeleteMessage(chatID, msgID string, forEveryone bool) error {
	if err := s.db.MarkMessageDeleted(msgID); err != nil {
		return err
	}
	s.emit("message:status", map[string]string{"id": msgID, "chat_id": chatID})
	s.emitSidebarAndUnread()

	if !forEveryone {
		return nil
	}
	myID := s.GetSelf().PeerID
	targets, groupID := s.chatTargets(chatID)
	dbBytes, _ := json.Marshal(protocol.DeleteMsgPayload{ChatID: chatID, MessageID: msgID})
	now := time.Now().Unix()
	for _, targetID := range targets {
		_ = s.sendOrQueueEnvelope(targetID, groupID, protocol.Envelope{
			Type:       protocol.TypeDeleteMsg,
			ID:         uuid.NewString(),
			FromPeerID: myID,
			ToPeerID:   targetID,
			GroupID:    groupID,
			Timestamp:  now,
			Payload:    dbBytes,
		}, "")
	}
	return nil
}

// ForwardMessage forwards an existing text message or local file to targetChatIDs.
func (s *Service) ForwardMessage(msgID string, targetChatIDs []string) error {
	msg, err := s.db.GetMessage(msgID)
	if err != nil {
		return err
	}
	if msg.IsDeleted {
		return errors.New("cannot forward deleted message")
	}
	for _, target := range targetChatIDs {
		if msg.TransferID != "" {
			if tr, tErr := s.db.GetTransferRecord(msg.TransferID); tErr == nil && tr.LocalPath != "" {
				if _, err := s.SendFiles(target, []string{tr.LocalPath}); err != nil {
					return err
				}
				continue
			}
		}
		if strings.TrimSpace(msg.Body) != "" {
			if _, err := s.SendMessage(target, msg.Body, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

// SearchMessages searches stored messages globally or within chatID.
func (s *Service) SearchMessages(query, chatID string) ([]storage.Message, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	return s.db.SearchMessages(q, chatID)
}

// ClearChat deletes all messages and transfer records for chatID.
func (s *Service) ClearChat(chatID string) error {
	if err := s.db.ClearChat(chatID); err != nil {
		return err
	}
	s.emit("message:status", map[string]string{"chat_id": chatID})
	s.emitSidebarAndUnread()
	return nil
}

// ExportChat exports chatID conversation history as a readable .txt file in DownloadDir.
func (s *Service) ExportChat(chatID string) (string, error) {
	msgs, err := s.db.ListMessages(chatID, 10000, 0)
	if err != nil {
		return "", err
	}
	chatName := chatID
	if strings.HasPrefix(chatID, "grp-") {
		if g, err := s.db.GetGroup(chatID); err == nil {
			chatName = g.Name
		}
	} else if p, err := s.db.GetPeer(chatID); err == nil {
		chatName = p.DisplayName
	}

	dlDir := s.GetSettings().DownloadDir
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return "", err
	}
	safeTitle := strings.NewReplacer(`<`, `_`, `>`, `_`, `:`, `_`, `"`, `_`, `/`, `_`, `\`, `_`, `|`, `_`, `?`, `_`, `*`, `_`).Replace(chatName)
	fileName := fmt.Sprintf("SleepyCatChat-%s-%s.txt", safeTitle, time.Now().Format("20060102-150405"))
	outPath := filepath.Join(dlDir, fileName)

	var sb strings.Builder
	for _, m := range msgs {
		ts := time.Unix(m.CreatedAt, 0).Format("2006-01-02 15:04")
		sender := m.SenderID
		if m.IsOutgoing {
			sender = s.GetSelf().DisplayName
		} else if p, err := s.db.GetPeer(m.SenderID); err == nil && p.DisplayName != "" {
			sender = p.DisplayName
		}
		body := m.Body
		if m.IsDeleted {
			body = "[Message deleted]"
		}
		sb.WriteString(fmt.Sprintf("[%s] %s: %s\n", ts, sender, body))
	}
	if err := os.WriteFile(outPath, []byte(sb.String()), 0o644); err != nil {
		return "", err
	}
	return outPath, nil
}

// ToggleMute toggles notification muting for a peer or group.
func (s *Service) ToggleMute(chatID, kind string) error {
	if kind == "group" || strings.HasPrefix(chatID, "grp-") {
		g, err := s.db.GetGroup(chatID)
		if err != nil {
			return err
		}
		if err := s.db.SetGroupMuted(chatID, !g.Muted); err != nil {
			return err
		}
	} else {
		p, err := s.db.GetPeer(chatID)
		if err != nil {
			return err
		}
		if err := s.db.SetPeerMuted(chatID, !p.Muted); err != nil {
			return err
		}
	}
	s.emitSidebarAndUnread()
	return nil
}

// SetPeerNickname sets or clears a local custom display name for peerID.
func (s *Service) SetPeerNickname(peerID, nickname string) error {
	if err := s.db.SetPeerNickname(peerID, strings.TrimSpace(nickname)); err != nil {
		return err
	}
	s.emitSidebarAndUnread()
	return nil
}

// SetSelfStatus updates the local user's status text and broadcasts it over LAN.
func (s *Service) SetSelfStatus(statusText string) error {
	statusText = strings.TrimSpace(statusText)
	if statusText == "" {
		statusText = "Available"
	}
	st := s.GetSettings()
	st.StatusText = statusText
	if err := s.UpdateSettings(st); err != nil {
		return err
	}
	s.mu.Lock()
	disc := s.discovery
	s.mu.Unlock()
	if disc != nil {
		_ = disc.SendHello()
	}
	return nil
}
