# LAN Messenger (WhatsApp-Style IP Messenger) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a lightweight, serverless, IP-based LAN messenger for Windows and macOS with a WhatsApp-inspired UI, background tray residency, instant file auto-download, offline queuing, persistent alphabetical peer list with pinning, LAN groups, and broadcast messaging.

**Architecture:** A single Go binary hosts a Wails v2 desktop shell (native WebView2 on Windows, WKWebView on macOS, `HideWindowOnClose: true`) paired with `fyne.io/systray` for always-on background operation. Peers discover each other via UDP broadcast (`24260`) plus manual IP entry, communicate over TOFU-verified TLS/TCP length-prefixed JSON frames, stream auto-downloaded files directly in 64 KB chunks, and persist all state locally in pure-Go SQLite (`modernc.org/sqlite`) with vanilla HTML/CSS/JS embedded via `embed.FS`.

**Tech Stack:** Go `1.27+`, Wails v2 (`github.com/wailsapp/wails/v2`), `modernc.org/sqlite`, `fyne.io/systray`, `github.com/google/uuid`, `github.com/gen2brain/beeep`, Vanilla HTML/CSS/ES Modules.

**Spec:** [docs/superpowers/specs/2026-12-18-lan-messenger-design.md](../specs/2026-12-18-lan-messenger-design.md)

## Global Constraints

- **Platforms:** Must compile and run cleanly on both Windows (`amd64`) and macOS (`arm64` / `amd64`).
- **Network:** Local IPv4 network only; zero internet, zero central server, no legacy IP Messenger (port 2425) dependency.
- **Storage:** Pure-Go SQLite (`modernc.org/sqlite`, no CGO) stored in `%AppData%\LANMsg` (Windows) or `~/Library/Application Support/LANMsg` (macOS).
- **Frontend:** Vanilla HTML/CSS/ES modules embedded via `embed.FS` (no Electron, no heavy JS runtime frameworks).
- **Background Lifecycle:** Closing the main window (`X`) hides to System Tray / Menu Bar; quitting happens explicitly via tray `Quit`.
- **Auto-Download:** Incoming files auto-download immediately into configured `Downloads/LANMsg/` without manual Accept; offline transfers stage locally and flush automatically on peer reconnect.

## Review Focus

- **Path traversal & overwrite on auto-download:** A peer sending `../../evil.bat` or duplicate `report.pdf` must resolve safely inside `Downloads/LANMsg/` with auto-suffixing (`report (1).pdf`) and never overwrite existing files (covered in Task 5).
- **Offline file staging resilience:** Deleting or moving an original file after queuing it for an offline peer must not break delivery when the peer returns online, and staged files must be cleaned up after delivery/cancel (covered in Task 5 & Task 8).
- **TOFU identity vs. DHCP IP reuse:** Keying TLS fingerprints by `peer_id` (not IP) must allow a peer's LAN IP to change over DHCP while rejecting an unexpected fingerprint change for an existing `peer_id` (covered in Task 2 & Task 7).
- **Segmented LAN / blocked UDP broadcast:** Adding a peer by `IP` or `IP:port` manually must complete a direct TCP handshake, persist the peer, and flush queued offline messages/files (covered in Task 6 & Task 7).
- **Hide-to-tray vs. Quit lifecycle:** Window close (`X`) must keep discovery, listener, and storage alive without sending `BYE`, whereas tray `Quit` must broadcast `BYE`, close SQLite, and exit (covered in Task 8 & Task 9).

---

### Task 1: Project Scaffold, Git Init & Local Config

**Files:**
- Create: `.gitignore`
- Create: `go.mod`
- Create: `internal/config/config.go`
- Test: `internal/config/config_test.go`

**Interfaces:**
- Consumes: Standard library (`os`, `path/filepath`, `encoding/json`) + `github.com/google/uuid`.
- Produces:
  - `type Settings struct` (`PeerID`, `DisplayName`, `ListenPort`, `DiscoveryPort`, `DownloadDir`, `Theme`, `ReadReceipts`, `NotifySound`, `NotifyOnRead`, `MaxAutoDownloadMB`)
  - `func DefaultDataDir() (string, error)`
  - `func DefaultDownloadDir() (string, error)`
  - `func LoadOrInit(dataDir string) (Settings, error)`
  - `func Save(dataDir string, s Settings) error`

- [ ] **Step 1: Initialize git repository and Go module**

Run: `git init; go mod init lanmsg`
Expected: Initialized git repository and created `go.mod`.

- [ ] **Step 2: Create `.gitignore` and install `github.com/google/uuid`**

Create `.gitignore` ignoring build binaries (`build/bin/`, `*.exe`, `*.app`, `*.dmg`), `*.db`, `*.db-wal`, `*.db-shm`, and `outbox/`.
Run: `go get github.com/google/uuid`
Expected: `go.mod` and `go.sum` updated cleanly.

- [ ] **Step 3: Write failing tests in `internal/config/config_test.go`**

```go
func TestLoadOrInitCreatesPersistentPeerID(t *testing.T) {
    dir := t.TempDir()
    s1, err := LoadOrInit(dir)
    if err != nil { t.Fatalf("unexpected err: %v", err) }
    if s1.PeerID == "" || s1.DiscoveryPort != 24260 || s1.MaxAutoDownloadMB != 500 {
        t.Fatalf("unexpected defaults: %+v", s1)
    }
    s2, err := LoadOrInit(dir)
    if err != nil { t.Fatalf("unexpected err: %v", err) }
    if s1.PeerID != s2.PeerID {
        t.Fatalf("peer_id changed across loads: %s != %s", s1.PeerID, s2.PeerID)
    }
}
```

- [ ] **Step 4: Run test to verify it fails**

Run: `go test ./internal/config -v`
Expected: FAIL (package/symbols undefined).

- [ ] **Step 5: Implement `internal/config/config.go`**

Implement `Settings`, `DefaultDataDir()` (`os.UserConfigDir()` + `"LANMsg"`), `DefaultDownloadDir()` (`os.UserHomeDir()` + `"Downloads/LANMsg"`), `LoadOrInit(dataDir string) (Settings, error)` (persisting `identity.json` with UUIDv4 `PeerID`, OS username/hostname default `DisplayName`, `ListenPort: 24261`, `DiscoveryPort: 24260`, `Theme: "light"`, `ReadReceipts: true`, `NotifySound: true`, `NotifyOnRead: false`, `MaxAutoDownloadMB: 500`), and `Save(dataDir string, s Settings) error`.

- [ ] **Step 6: Run test to verify it passes and commit**

Run: `go test ./internal/config -v`
Expected: PASS.
```bash
git add .gitignore go.mod go.sum internal/config/config.go internal/config/config_test.go
git commit -m "chore: scaffold project and implement local config/identity"
```

---

### Task 2: Wire Protocol Codec & TOFU TLS Identity

**Files:**
- Create: `internal/protocol/types.go`
- Create: `internal/protocol/codec.go`
- Create: `internal/protocol/tls.go`
- Test: `internal/protocol/protocol_test.go`

**Interfaces:**
- Consumes: `net`, `crypto/tls`, `crypto/ecdsa`, `crypto/x509`, `encoding/json`.
- Produces:
  - Constants: `ProtoVersion = 1`, message types (`TypeHello`, `TypeBye`, `TypeHandshake`, `TypeText`, `TypeAck`, `TypeRead`, `TypeTyping`, `TypeGroupSync`, `TypeFileOffer`, `TypeFileChunk`, `TypeFileDone`, `TypeFileCancel`)
  - Structs: `HelloPacket`, `Envelope` (`Type`, `ID`, `FromPeerID`, `ToPeerID`, `GroupID`, `Timestamp`, `Payload json.RawMessage`), `TextPayload` (`Body`, `ReplyToID`, `ReplyPreview`, `Broadcast`), `AckPayload` (`MessageID`, `Status`), `ReadPayload` (`ChatID`, `MessageIDs`), `TypingPayload` (`ChatID`, `IsTyping`), `GroupSyncPayload` (`GroupID`, `Name`, `MemberIDs`, `Version`, `UpdatedAt`), `FileOfferPayload` (`TransferID`, `GroupID`, `FileName`, `RelPath`, `Size`, `IsFolder`, `MimeType`, `SHA256`), `FileChunkPayload` (`TransferID`, `Seq`, `Data []byte`), `FileDonePayload` (`TransferID`, `OK`, `Error`)
  - `func WriteFrame(w io.Writer, env Envelope) error`
  - `func ReadFrame(r io.Reader) (Envelope, error)`
  - `func EnsureIdentityCert(certDir, peerID string) (tls.Certificate, string, error)` (returns cert + SHA-256 hex fingerprint)
  - `func ServerTLSConfig(cert tls.Certificate) *tls.Config`
  - `func ClientTLSConfig(expectedFingerprint string, onFirstUse func(fp string) error) *tls.Config`

- [ ] **Step 1: Write failing tests in `internal/protocol/protocol_test.go`**

Test:
1. `TestFrameRoundTrip`: `WriteFrame` then `ReadFrame` over `bytes.Buffer` preserves `Envelope` and rejects oversized frames (`> 8 MB`).
2. `TestTOFUAllowsFirstUseAndRejectsMismatch`: `EnsureIdentityCert` creates deterministic cert on disk; `ClientTLSConfig` accepts first fingerprint via `onFirstUse`, accepts matching `expectedFingerprint`, and returns an error when a different cert is presented for the same `peer_id`.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/protocol -v`
Expected: FAIL (package/symbols undefined).

- [ ] **Step 3: Implement `types.go`, `codec.go`, and `tls.go`**

Use 4-byte big-endian uint32 length prefix + JSON body in `codec.go` (reject frames > `8<<20` bytes). In `tls.go`, generate ECDSA P-256 self-signed cert/key saved to `certDir/peer.crt` and `certDir/peer.key`, compute `sha256.Sum256(cert.Raw)` hex fingerprint, and implement `VerifyPeerCertificate` in `ClientTLSConfig` using `expectedFingerprint` or `onFirstUse`.

- [ ] **Step 4: Run tests to verify pass and commit**

Run: `go test ./internal/protocol -v`
Expected: PASS.
```bash
git add internal/protocol/
git commit -m "feat: add length-prefixed wire protocol and TOFU TLS identity"
```

---

### Task 3: SQLite Storage — Schema, Peers, Pinning & Alphabetical List

**Files:**
- Create: `internal/storage/db.go`
- Create: `internal/storage/peers.go`
- Test: `internal/storage/peers_test.go`

**Interfaces:**
- Consumes: `modernc.org/sqlite`, `internal/config.Settings`.
- Produces:
  - `type DB struct`
  - `func Open(dbPath string) (*DB, error)`
  - `func (d *DB) Close() error`
  - `type Peer struct` (`PeerID`, `DisplayName`, `IP`, `Port`, `Online`, `Pinned`, `LastSeen`, `CertFingerprint`, `UnreadCount`, `LastMessage`, `LastMessageAt`)
  - `func (d *DB) UpsertPeer(p Peer) error`
  - `func (d *DB) SetPeerOnline(peerID string, online bool, lastSeen int64) error`
  - `func (d *DB) SetPeerPinned(peerID string, pinned bool) error`
  - `func (d *DB) SetPeerFingerprint(peerID, fp string) error`
  - `func (d *DB) GetPeer(peerID string) (Peer, error)`
  - `func (d *DB) ListPeers() ([]Peer, error)` (returns all known peers, online and offline, **pinned first, then sorted alphabetically by `DisplayName` case-insensitive**)

- [ ] **Step 1: Install `modernc.org/sqlite` and write failing test in `internal/storage/peers_test.go`**

Run: `go get modernc.org/sqlite`
Write `TestListPeersKeepsOfflineAndSortsPinnedThenAlphabetical`: insert peers `Zara` (online), `alice` (offline), `Bob` (online), pin `Zara`, mark `alice` offline; verify `ListPeers()` returns `[Zara (pinned, online), alice (offline), Bob (online)]`.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/storage -v`
Expected: FAIL.

- [ ] **Step 3: Implement `db.go` and `peers.go`**

Create SQLite schema in `db.go` (`PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON;`) with tables `peers`, `groups`, `group_members`, `messages`, `transfers`, `outbox`, `settings`. Implement peer methods in `peers.go` with `ORDER BY pinned DESC, LOWER(display_name) ASC, peer_id ASC`.

- [ ] **Step 4: Run tests to verify pass and commit**

Run: `go test ./internal/storage -v`
Expected: PASS.
```bash
git add go.mod go.sum internal/storage/db.go internal/storage/peers.go internal/storage/peers_test.go
git commit -m "feat: add pure-Go SQLite storage with persistent sorted peer list"
```

---

### Task 4: SQLite Storage — Messages, Groups, Outbox & Settings

**Files:**
- Create: `internal/storage/messages.go`
- Create: `internal/storage/groups.go`
- Test: `internal/storage/messages_test.go`

**Interfaces:**
- Consumes: `internal/storage.DB`.
- Produces:
  - `type Message struct` (`ID`, `ChatID`, `ChatType` `"dm"|"group"`, `SenderID`, `Body`, `ReplyToID`, `ReplyPreview`, `Status` `"queued"|"sent"|"delivered"|"read"`, `TransferID`, `CreatedAt`, `IsOutgoing`)
  - `type Group struct` (`GroupID`, `Name`, `Pinned`, `Version`, `MemberIDs []string`, `UpdatedAt`, `UnreadCount`, `LastMessage`, `LastMessageAt`)
  - `type OutboxItem struct` (`ID`, `TargetPeerID`, `GroupID`, `MsgType`, `PayloadJSON`, `StagedPath`, `TransferID`, `CreatedAt`, `Attempts`)
  - `func (d *DB) SaveMessage(m Message) error`
  - `func (d *DB) UpdateMessageStatus(id, status string) error`
  - `func (d *DB) MarkChatRead(chatID string) ([]string, error)` (returns message IDs newly marked read)
  - `func (d *DB) ListMessages(chatID string, limit, offset int) ([]Message, error)`
  - `func (d *DB) EnqueueOutbox(item OutboxItem) error`
  - `func (d *DB) ListOutboxForPeer(peerID string) ([]OutboxItem, error)`
  - `func (d *DB) DeleteOutbox(id int64) error`
  - `func (d *DB) UpsertGroup(g Group) error`
  - `func (d *DB) SetGroupPinned(groupID string, pinned bool) error`
  - `func (d *DB) ListGroups() ([]Group, error)`
  - `func (d *DB) GetGroup(groupID string) (Group, error)`
  - `func (d *DB) SaveTransferRecord(t TransferRecord) error` / `GetTransferRecord(id string) (TransferRecord, error)`

- [ ] **Step 1: Write failing tests in `internal/storage/messages_test.go`**

Test:
1. `TestMessageLifecycleAndReadMarking`: save incoming unread messages -> `MarkChatRead` clears unread count and returns IDs -> `UpdateMessageStatus` transitions `queued -> sent -> delivered -> read`.
2. `TestOutboxQueueAndGroupPersistence`: enqueue text & staged file outbox items for offline peer -> `ListOutboxForPeer` returns FIFO order -> `UpsertGroup` + `ListGroups` returns pinned groups first, then alphabetical.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/storage -v`
Expected: FAIL.

- [ ] **Step 3: Implement `messages.go` and `groups.go`**

Implement transactional CRUD for messages, outbox, transfers, and groups (`ORDER BY pinned DESC, LOWER(name) ASC`).

- [ ] **Step 4: Run tests to verify pass and commit**

Run: `go test ./internal/storage -v`
Expected: PASS.
```bash
git add internal/storage/messages.go internal/storage/groups.go internal/storage/messages_test.go
git commit -m "feat: add message history, outbox queue, and group storage"
```

---

### Task 5: File Safety, Outbox Staging & Auto-Download Transfer Engine

**Files:**
- Create: `internal/transfer/safety.go`
- Create: `internal/transfer/manager.go`
- Test: `internal/transfer/transfer_test.go`

**Interfaces:**
- Consumes: `internal/protocol`, `internal/config.Settings`.
- Produces:
  - `type ProgressEvent struct` (`TransferID`, `ChatID`, `FileName`, `BytesDone`, `TotalBytes`, `Status` `"queued"|"sending"|"receiving"|"done"|"failed"|"canceled"`, `SavedPath`, `WarningExec`)
  - `func SanitizeRelPath(raw string) (string, error)`
  - `func SafeDestPath(baseDir, senderFolder, relPath string) (string, error)`
  - `func IsExecutableExt(path string) bool`
  - `func StagePayload(outboxDir, transferID, srcPath string) (stagedPath string, isFolder bool, size int64, sha256Hex string, err error)`
  - `func CleanupStaged(stagedPath string) error`
  - `type Manager struct`
  - `func NewManager(downloadDir, outboxDir string, maxAutoMB int, onProgress func(ProgressEvent)) *Manager`
  - `func (m *Manager) PrepareIncoming(offer protocol.FileOfferPayload, senderName string) (*IncomingSession, error)`
  - `func (s *IncomingSession) WriteChunk(seq uint64, data []byte) error`
  - `func (s *IncomingSession) Finalize() (savedPath string, err error)`
  - `func (m *Manager) StreamOutgoing(ctx context.Context, transferID, chatID, srcPath, groupID string, send func(protocol.Envelope) error, myPeerID, toPeerID string) error`
  - `func (m *Manager) Cancel(transferID string)`

- [ ] **Step 1: Write failing tests in `internal/transfer/transfer_test.go`**

Test:
1. `TestSafeDestPathBlocksTraversalAndAutoSuffixes`: `../../startup.bat` errors or strips traversal strictly inside `baseDir`; writing `report.pdf` twice produces `report.pdf` and `report (1).pdf`.
2. `TestIsExecutableExt`: detects `.exe`, `.bat`, `.cmd`, `.ps1`, `.sh`, `.app`, `.msi`, `.dmg` as `true`; `.png`, `.pdf` as `false`.
3. `TestStageAndAutoDownloadFolderRoundTrip`: `StagePayload` copies a temp directory even after original source is deleted -> `StreamOutgoing` streams chunks -> `PrepareIncoming` + `WriteChunk` + `Finalize` extracts safely with matching SHA-256 and `CleanupStaged` removes staging.
4. `TestMaxAutoDownloadSizeRejectsOversize`: rejects incoming offer exceeding `maxAutoMB`.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/transfer -v`
Expected: FAIL.

- [ ] **Step 3: Implement `safety.go` and `manager.go`**

Use `archive/tar` for folder streaming (preserving relative paths, validated strictly with `SanitizeRelPath` during extraction), 64 KB chunks for file streaming, SHA-256 verification on finalize, and atomic temp-file rename/auto-suffix on destination.

- [ ] **Step 4: Run tests to verify pass and commit**

Run: `go test ./internal/transfer -v`
Expected: PASS.
```bash
git add internal/transfer/
git commit -m "feat: add safe auto-download transfer engine and offline staging"
```

---

### Task 6: LAN Peer Discovery (UDP Broadcast + Manual IP + Timeout Reaper)

**Files:**
- Create: `internal/discovery/discovery.go`
- Test: `internal/discovery/discovery_test.go`

**Interfaces:**
- Consumes: `internal/protocol.HelloPacket`, `net`.
- Produces:
  - `type DiscoveredPeer struct` (`PeerID`, `DisplayName`, `IP`, `Port`, `SeenAt`)
  - `type Service struct`
  - `func New(myPeerID, displayName string, tcpPort, udpPort int, onPeer func(DiscoveredPeer), onBye func(peerID string), onTimeout func(peerID string)) *Service`
  - `func (s *Service) Start(ctx context.Context) error`
  - `func (s *Service) UpdateDisplayName(name string)`
  - `func (s *Service) SendBye() error`
  - `func (s *Service) BroadcastAddresses() []net.IP`

- [ ] **Step 1: Write failing tests in `internal/discovery/discovery_test.go`**

Test:
1. `TestHelloAndByeLoopback`: two `discovery.Service` instances on localhost/ephemeral UDP port discover each other (`onPeer` fires with matching `PeerID` and `Port`), and `SendBye()` triggers `onBye`.
2. `TestPeerTimeoutReaper`: peer not refreshed within configured timeout triggers `onTimeout(peerID)`.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/discovery -v`
Expected: FAIL.

- [ ] **Step 3: Implement `internal/discovery/discovery.go`**

Enumerate active non-loopback IPv4 interfaces (`net.Interfaces()`), compute directed subnet broadcast addresses (`ip | ^mask`), broadcast JSON `HelloPacket` every 4s, ignore packets matching own `myPeerID`, and run reaper every 3s marking peers silent >15s as offline.

- [ ] **Step 4: Run tests to verify pass and commit**

Run: `go test ./internal/discovery -v`
Expected: PASS.
```bash
git add internal/discovery/
git commit -m "feat: add LAN UDP discovery and offline peer reaper"
```

---

### Task 7: Direct TLS/TCP Transport & Manual IP Handshake

**Files:**
- Create: `internal/transport/transport.go`
- Test: `internal/transport/transport_test.go`

**Interfaces:**
- Consumes: `internal/protocol`, `internal/storage.DB`.
- Produces:
  - `type Handler interface` (`OnEnvelope(peerID, remoteIP string, env protocol.Envelope)`, `OnPeerHandshake(peerID, displayName, ip string, port int, fp string)`)
  - `type Node struct`
  - `func NewNode(myPeerID, myName string, listenPort int, cert tls.Certificate, db *storage.DB, handler Handler) *Node`
  - `func (n *Node) Start(ctx context.Context) (int, error)` (returns actual bound port)
  - `func (n *Node) Send(ctx context.Context, targetIP string, targetPort int, targetPeerID string, env protocol.Envelope) error`
  - `func (n *Node) DialManualIP(ctx context.Context, ip string, port int) (storage.Peer, error)`

- [ ] **Step 1: Write failing tests in `internal/transport/transport_test.go`**

Test:
1. `TestDirectHandshakeAndMessageExchange`: Node A calls `DialManualIP` to Node B (`127.0.0.1:portB`) -> handshake exchanges `peer_id` & `display_name`, stores TOFU fingerprint in `DB`, then Node A sends `TypeText` envelope and Node B receives it via `Handler.OnEnvelope`.
2. `TestTOFURejectsSpoofedPeerCert`: after Node A learns Node B's fingerprint, replacing Node B's cert with a different key causes `Send` to fail with fingerprint mismatch error.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/transport -v`
Expected: FAIL.

- [ ] **Step 3: Implement `internal/transport/transport.go`**

Listen with `tls.Listen`, handle incoming connections concurrently (`ReadFrame` loop), perform `TypeHandshake` exchange on new connections, and use `db.GetPeer` + `db.SetPeerFingerprint` inside `ClientTLSConfig` for TOFU validation.

- [ ] **Step 4: Run tests to verify pass and commit**

Run: `go test ./internal/transport -v`
Expected: PASS.
```bash
git add internal/transport/
git commit -m "feat: add TOFU TLS/TCP transport and manual IP handshake"
```

---

### Task 8: Core App Service, Offline Outbox Flush, Groups, Broadcast & Notifications

**Files:**
- Create: `internal/notify/notify.go`
- Create: `internal/app/service.go`
- Test: `internal/app/service_test.go`

**Interfaces:**
- Consumes: `internal/config`, `internal/storage`, `internal/protocol`, `internal/discovery`, `internal/transport`, `internal/transfer`, `github.com/gen2brain/beeep`.
- Produces:
  - `type SidebarItem struct` (`ID`, `Name`, `Kind` `"dm"|"group"`, `Online`, `Pinned`, `IP`, `LastSeen`, `UnreadCount`, `LastMessage`, `LastMessageAt`, `MemberIDs []string`)
  - `type ToastEvent struct` (`Kind` `"queued"|"sent"|"delivered"|"read"|"received"|"error"`, `Title`, `Body`, `ChatID`)
  - `type Service struct`
  - `func NewService(dataDir string, emit func(event string, data any)) (*Service, error)`
  - `func (s *Service) Start(ctx context.Context) error`
  - `func (s *Service) Shutdown()`
  - `func (s *Service) SetWindowFocused(focused bool)`
  - Bound UI methods: `GetSelf()`, `GetSettings()`, `UpdateSettings(config.Settings)`, `GetSidebarItems()`, `GetMessages(chatID string)`, `SendMessage(chatID, body, replyToID string)`, `SendBroadcast(peerIDs []string, body string, filePaths []string)`, `CreateGroup(name string, memberIDs []string)`, `SendFiles(chatID string, paths []string)`, `CancelTransfer(transferID string)`, `TogglePin(chatID, kind string)`, `AddPeerByIP(ipPort string)`, `MarkAsRead(chatID string)`, `SendTyping(chatID string, isTyping bool)`, `OpenPath(path string)`

- [ ] **Step 1: Install `github.com/gen2brain/beeep` and write failing tests in `internal/app/service_test.go`**

Run: `go get github.com/gen2brain/beeep`
Test using two in-process `Service` instances (`svcA`, `svcB` on isolated temp dirs & loopback ports):
1. `TestOfflineMessageAndFileAutoFlush`: `svcA` sends text + file to offline `svcB` -> saved as `queued` in outbox + `notify:toast` emitted (`Kind: "queued"`). `svcB` starts/comes online -> `svcA` auto-flushes text + file -> `svcB` auto-downloads file into `DownloadDir` and `svcA` updates status to `delivered`.
2. `TestReadReceiptAndReadNotification`: `svcB` calls `MarkAsRead` -> `svcA` updates message status to `read` and emits `notify:toast` when `NotifyOnRead` is enabled.
3. `TestGroupAndBroadcastFanout`: `svcA` creates a LAN group with `svcB`, sends a group message, and `svcB` receives `GroupSync` + message inside that group thread.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/app -v`
Expected: FAIL.

- [ ] **Step 3: Implement `internal/notify/notify.go` and `internal/app/service.go`**

Wire discovery callbacks (`OnPeer`, `OnBye`, `OnTimeout`), transport handler, transfer progress, SQLite persistence, per-peer outbox flush worker, `GROUP_SYNC` fan-out, and desktop notifications (`beeep.Notify` when `!windowFocused`, plus `notify:toast` Wails events for queued/sent/delivered/read).

- [ ] **Step 4: Run tests to verify pass and commit**

Run: `go test ./internal/app -v`
Expected: PASS.
```bash
git add go.mod go.sum internal/notify/ internal/app/
git commit -m "feat: add core AppService with offline outbox flush, groups, and notifications"
```

---

### Task 9: Wails v2 Desktop Shell & System Tray Integration

**Files:**
- Create: `wails.json`
- Create: `internal/tray/tray.go`
- Create: `internal/tray/icon.png` (and `.ico` embedded bytes)
- Create: `cmd/lanmsg/main.go`
- Create: `frontend/index.html` (minimal valid placeholder so `embed.FS` compiles before Task 10 builds full UI)
- Test: `internal/tray/tray_test.go`

**Interfaces:**
- Consumes: `internal/app.Service`, `github.com/wailsapp/wails/v2`, `fyne.io/systray`.
- Produces:
  - `func tray.Run(onOpen func(), onQuit func()) (setUnread func(count int), exit func())`
  - Runnable Wails v2 desktop binary (`cmd/lanmsg/main.go`) with `HideWindowOnClose: true`, embedded `frontend/`, tray Open/Quit menu, and graceful `svc.Shutdown()` on Quit.

- [ ] **Step 1: Install Wails v2 and systray packages, write `internal/tray/tray_test.go`**

Run: `go get github.com/wailsapp/wails/v2@latest fyne.io/systray@latest`
Write a unit test verifying tray icon bytes are non-empty valid PNG/ICO headers and `FormatTooltip(unread int)` returns `"LANMsg"` when `0` and `"LANMsg (3 unread)"` when `3`.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/tray -v`
Expected: FAIL.

- [ ] **Step 3: Implement `tray.go`, `wails.json`, placeholder `frontend/index.html`, and `cmd/lanmsg/main.go`**

Generate minimal valid tray icon asset (`internal/tray/icon.png` / `icon.ico`), implement `tray.go` wrapping `fyne.io/systray`, and configure `cmd/lanmsg/main.go` with `wails.Run(&options.App{ HideWindowOnClose: true, Bind: []any{svc}, OnStartup: ..., OnDomReady: ..., OnBeforeClose: ... })` so closing the window hides to tray and tray `Quit` calls `svc.Shutdown()` + `runtime.Quit(ctx)`.

- [ ] **Step 4: Verify compilation and tests pass, then commit**

Run: `go test ./...; go build ./cmd/lanmsg`
Expected: All Go tests PASS and binary compiles cleanly.
```bash
git add wails.json internal/tray/ cmd/lanmsg/ frontend/index.html go.mod go.sum
git commit -m "feat: add Wails v2 desktop shell and background system tray"
```

---

### Task 10: WhatsApp-Style Frontend UI & Cross-Platform Build Scripts

**Files:**
- Modify: `frontend/index.html`
- Create: `frontend/css/app.css`
- Create: `frontend/js/api.js`
- Create: `frontend/js/ui.js`
- Create: `frontend/js/app.js`
- Create: `scripts/build-windows.ps1`
- Create: `scripts/build-macos.sh`

**Interfaces:**
- Consumes: Wails JS bindings (`window.go.app.Service.*` and `window.runtime.EventsOn(...)`).
- Produces: Complete WhatsApp-style two-pane UI and platform packaging scripts.

- [ ] **Step 1: Build semantic layout in `frontend/index.html` and WhatsApp light/dark CSS in `frontend/css/app.css`**

Include:
- Left sidebar: self profile header, quick buttons (`New Group`, `Broadcast`, `Add IP`, `Theme`, `Settings`), search input, pinned + alphabetical peer/group list with green/grey online dot, unread badge, pin button, last-seen/snippet.
- Right pane: active chat header (name, IP, online/offline/typing status), scrollable timeline with date dividers, left/right chat bubbles, reply quote preview, ticks (`clock` queued, `✓` sent, `✓✓` delivered, blue `✓✓` read), inline image thumbnail lightbox, auto-downloaded file cards (with folder/open action & executable warning badge), drag-and-drop overlay, emoji picker popover, composer (`Enter` send, `Shift+Enter` newline).
- Modals: Add Peer by IP, Create Group, Quick Broadcast, Settings (display name, download folder, max auto-download MB, read receipts, notification sound, notify-on-read).
- Toast container for queued/sent/delivered/read/error feedback.

- [ ] **Step 2: Implement `frontend/js/api.js`, `frontend/js/ui.js`, and `frontend/js/app.js`**

Bind all Wails backend methods (`GetSidebarItems`, `GetMessages`, `SendMessage`, `SendBroadcast`, `CreateGroup`, `SendFiles`, `CancelTransfer`, `TogglePin`, `AddPeerByIP`, `MarkAsRead`, `SendTyping`, `GetSettings`, `UpdateSettings`, `OpenPath`), subscribe to `peer:updated`, `message:new`, `message:status`, `typing:update`, `transfer:progress`, and `notify:toast`, and handle window focus/blur events for read receipts.

- [ ] **Step 3: Create `scripts/build-windows.ps1` and `scripts/build-macos.sh`**

Provide repeatable build scripts checking/installing `wails` CLI and producing Windows `.exe` (`wails build -platform windows/amd64`) and macOS universal `.app` (`wails build -platform darwin/universal`).

- [ ] **Step 4: Run full verification and commit**

Run: `go test -race ./...; go vet ./...; go build ./cmd/lanmsg` (note: if `-race` requires CGO on Windows and gcc isn't installed, run `go test ./...` and note it).
Verify Windows Wails build if `wails` CLI is installed, or `go build ./cmd/lanmsg`.
```bash
git add frontend/ scripts/
git commit -m "feat: add WhatsApp-style UI and Windows/macOS build scripts"
```

---

## Self-Review Check
- **Spec coverage:** Every spec item mapped — Task 1 (identity/config), Task 2 (TLS/TOFU + JSON frames), Task 3–4 (SQLite persistence, offline peers, alphabetical + pinned sort, outbox, groups), Task 5 (auto-download, safety, offline file staging), Task 6–7 (UDP discovery + manual IP), Task 8 (notifications for receive/queue/send/read, broadcast, groups), Task 9 (background tray + HideWindowOnClose), Task 10 (WhatsApp UI + Mac/Win build scripts).
- **Consistency:** Method/type names (`Settings`, `Peer`, `Group`, `Message`, `OutboxItem`, `SidebarItem`, `ToastEvent`, `ProgressEvent`, `Envelope`) match across all `Interfaces:` blocks.
