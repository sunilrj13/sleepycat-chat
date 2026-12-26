package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"

	"lanmsg/internal/protocol"
)

// DiscoveredPeer represents a live peer announcement received over UDP.
type DiscoveredPeer struct {
	PeerID      string
	DisplayName string
	StatusText  string
	IP          string
	Port        int
	SeenAt      time.Time
}

// Service manages UDP presence broadcasts, listening, and offline timeout reaping.
type Service struct {
	myPeerID  string
	tcpPort   int
	udpPort   int
	onPeer    func(DiscoveredPeer)
	onBye     func(peerID string)
	onTimeout func(peerID string)

	BindAddr      string
	TargetAddrs   []net.IP
	HelloInterval time.Duration
	PeerTimeout   time.Duration
	ReapInterval  time.Duration

	mu            sync.Mutex
	displayName   string
	statusText    string
	seen          map[string]time.Time
	pc            net.PacketConn
	cachedBcast   []net.IP
	cachedBcastAt time.Time
}

// New creates a LAN UDP discovery service.
func New(myPeerID, displayName string, tcpPort, udpPort int, onPeer func(DiscoveredPeer), onBye func(string), onTimeout func(string)) *Service {
	return &Service{
		myPeerID:      myPeerID,
		displayName:   displayName,
		tcpPort:       tcpPort,
		udpPort:       udpPort,
		onPeer:        onPeer,
		onBye:         onBye,
		onTimeout:     onTimeout,
		HelloInterval: 4 * time.Second,
		PeerTimeout:   15 * time.Second,
		ReapInterval:  3 * time.Second,
		seen:          make(map[string]time.Time),
	}
}

// UpdateDisplayName updates the display name announced in subsequent HELLO packets.
func (s *Service) UpdateDisplayName(name string) {
	s.mu.Lock()
	s.displayName = name
	s.mu.Unlock()
}

// UpdateStatusText updates the user status announced in subsequent HELLO packets.
func (s *Service) UpdateStatusText(status string) {
	s.mu.Lock()
	s.statusText = status
	s.mu.Unlock()
}

// RecordSeen marks peerID as recently active (used by direct TCP handshakes too).
func (s *Service) RecordSeen(peerID string, at time.Time) {
	s.mu.Lock()
	s.seen[peerID] = at
	s.mu.Unlock()
}

// Start binds the UDP discovery socket and begins periodic HELLO broadcasts and reaping.
func (s *Service) Start(ctx context.Context) error {
	addr := fmt.Sprintf("%s:%d", s.BindAddr, s.udpPort)
	pc, err := net.ListenPacket("udp4", addr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.pc = pc
	s.mu.Unlock()

	go s.readLoop(ctx, pc)
	go s.broadcastLoop(ctx)
	go s.runReaper(ctx)

	go func() {
		<-ctx.Done()
		_ = pc.Close()
	}()
	return nil
}

func (s *Service) readLoop(ctx context.Context, pc net.PacketConn) {
	buf := make([]byte, 4096)
	for {
		n, remote, err := pc.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		var pkt protocol.HelloPacket
		if err := json.Unmarshal(buf[:n], &pkt); err != nil {
			continue
		}
		if pkt.PeerID == "" || pkt.PeerID == s.myPeerID {
			continue
		}
		udpAddr, ok := remote.(*net.UDPAddr)
		if !ok {
			continue
		}
		ip := udpAddr.IP.String()
		switch pkt.Type {
		case protocol.TypeHello:
			now := time.Now()
			s.RecordSeen(pkt.PeerID, now)
			if s.onPeer != nil {
				s.onPeer(DiscoveredPeer{
					PeerID:      pkt.PeerID,
					DisplayName: pkt.DisplayName,
					StatusText:  pkt.StatusText,
					IP:          ip,
					Port:        pkt.ListenPort,
					SeenAt:      now,
				})
			}
		case protocol.TypeBye:
			s.mu.Lock()
			delete(s.seen, pkt.PeerID)
			s.mu.Unlock()
			if s.onBye != nil {
				s.onBye(pkt.PeerID)
			}
		}
	}
}

func (s *Service) broadcastLoop(ctx context.Context) {
	_ = s.SendHello()
	ticker := time.NewTicker(s.HelloInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = s.SendHello()
		}
	}
}

func (s *Service) runReaper(ctx context.Context) {
	ticker := time.NewTicker(s.ReapInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			var expired []string
			s.mu.Lock()
			for id, last := range s.seen {
				if now.Sub(last) > s.PeerTimeout {
					expired = append(expired, id)
					delete(s.seen, id)
				}
			}
			s.mu.Unlock()
			if s.onTimeout != nil {
				for _, id := range expired {
					s.onTimeout(id)
				}
			}
		}
	}
}

// SendHello broadcasts a presence announcement packet.
func (s *Service) SendHello() error {
	return s.sendPacket(protocol.TypeHello)
}

// SendBye broadcasts a clean offline announcement packet.
func (s *Service) SendBye() error {
	return s.sendPacket(protocol.TypeBye)
}

func (s *Service) sendPacket(pktType string) error {
	s.mu.Lock()
	name := s.displayName
	status := s.statusText
	pc := s.pc
	targets := s.TargetAddrs
	s.mu.Unlock()

	if len(targets) == 0 {
		s.mu.Lock()
		if len(s.cachedBcast) == 0 || time.Since(s.cachedBcastAt) > 30*time.Second {
			s.cachedBcast = s.BroadcastAddresses()
			s.cachedBcastAt = time.Now()
		}
		targets = s.cachedBcast
		s.mu.Unlock()
	}
	pkt := protocol.HelloPacket{
		Version:     protocol.ProtoVersion,
		Type:        pktType,
		PeerID:      s.myPeerID,
		DisplayName: name,
		ListenPort:  s.tcpPort,
		StatusText:  status,
	}
	data, err := json.Marshal(pkt)
	if err != nil {
		return err
	}
	for _, ip := range targets {
		dst := &net.UDPAddr{IP: ip, Port: s.udpPort}
		if pc != nil {
			_, _ = pc.WriteTo(data, dst)
		} else {
			c, err := net.DialUDP("udp4", nil, dst)
			if err == nil {
				_, _ = c.Write(data)
				_ = c.Close()
			}
		}
	}
	return nil
}

// BroadcastAddresses returns directed IPv4 broadcast addresses for active local interfaces.
func (s *Service) BroadcastAddresses() []net.IP {
	seen := make(map[string]bool)
	var out []net.IP
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				ipNet, ok := a.(*net.IPNet)
				if !ok {
					continue
				}
				ip4 := ipNet.IP.To4()
				if ip4 == nil || len(ipNet.Mask) != net.IPv4len {
					continue
				}
				bcast := make(net.IP, 4)
				for i := 0; i < 4; i++ {
					bcast[i] = ip4[i] | ^ipNet.Mask[i]
				}
				key := bcast.String()
				if !seen[key] {
					seen[key] = true
					out = append(out, bcast)
				}
			}
		}
	}
	if !seen["255.255.255.255"] {
		out = append(out, net.IPv4bcast)
	}
	return out
}
