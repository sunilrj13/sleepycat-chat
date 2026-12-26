# Design Spec: Lightweight Cross-Platform LAN Messenger (WhatsApp-Style IP Messenger)

**Date:** 2026-12-18  
**Status:** Ready for User Approval  
**Target Platforms:** Windows (amd64) & macOS (arm64 / amd64)  
**Tech Stack:** Go (`1.27+`), Wails v2, System Tray (`fyne.io/systray`), Pure-Go SQLite (`modernc.org/sqlite`), Vanilla HTML/CSS/JS  

---

## 1. Intent & Why

Classic IP Messenger is loved in offices and local networks for being serverless, fast, and zero-config, with background tray presence and instant broadcasts, but its UI is dated and it lacks modern messaging conveniences (conversation threads, delivery/read states, inline image previews, reply quotes, pinned contacts). Meanwhile, modern chat apps require internet, central servers, or heavy Electron runtimes.

This project builds a **lightweight, serverless, IP-based LAN messenger** with a **WhatsApp-inspired UI** that runs natively in the background on **Windows and macOS** over a local network—no internet, no accounts, no central server.

---

## 2. Goals, Non-Goals, and Anti-Goals

### Goals
- **Zero-server LAN communication:** Automatic peer discovery on the local subnet plus manual IP entry when network segmentation/VLANs block broadcast traffic.
- **Always-on background presence (Tray / Menu Bar):** Closing the main window hides it to the Windows System Tray / macOS Menu Bar (just like classic IP Messenger) so the user remains reachable at all times; quitting happens explicitly from the tray menu.
- **WhatsApp-style UI:** Familiar two-pane layout:
  - **Sidebar:** Always shows **all known peers** (both online and offline), **pinned contacts/groups at the top**, sorted **alphabetically by display name**, with online/offline indicators, unread count badges, search, and pin/unpin controls.
  - **Chat Pane:** Message bubbles, timestamps, queued/sent/delivered/read ticks, typing indicator, reply quotes, inline image previews, and auto-downloaded file cards.
- **Instant Auto-Download + Offline Queuing:** Sent files and messages automatically download into the receiver's local save folder as soon as delivered. When a peer is offline, **both text messages and files/folders** are queued locally and automatically flushed once the peer comes online.
- **Full Event Notifications:** Notifications/feedback for message received, message queued, message sent/delivered, and message opened/read (with configurable sound/toast preferences).
- **Group & Broadcast Messaging:** Support for both **LAN Groups** (persistent named group threads with P2P fan-out) and **Quick Broadcast** (send one message/file to multiple selected peers at once).
- **Local Persistence:** Full chat history, peer list, pinned status, transfers, and preferences stored locally on each machine.

### Non-Goals (v1)
- **No legacy IP Messenger (port 2425) compatibility:** Uses a clean custom protocol designed for modern features.
- **No internet / WAN / cloud relay:** Strictly local IP network only.
- **No user accounts / auth server:** Identity is local to the machine (UUID + configurable display name).
- **No audio/video calling or voice notes** in v1.
- **No mobile clients** (Windows & macOS desktop only).

### Anti-Goals
- **No Electron-level bloat:** Keep binary size small (~10–20 MB) and memory footprint low; avoid bundled Chromium or heavy frontend frameworks.
- **No central coordinator requirement:** Any two machines on the same Wi-Fi/LAN must work with zero server setup.

---

## 3. Constraints

- **Network:** Local network only (IPv4 LAN / Wi-Fi / direct Ethernet). Must support manual IP(:port) peer addition where UDP broadcast is blocked.
- **Platforms:** Must compile and run cleanly on both **Windows** and **macOS**.
- **CGO Strategy:** Keep storage pure-Go (`modernc.org/sqlite`, no CGO). System tray integration uses `fyne.io/systray` (CGO-free Win32 syscall on Windows; standard Cocoa binding on macOS when building the `.app` bundle).

---

## 4. Approaches Considered

1. **Approach 1 (Selected): Custom LAN Protocol + Go + Wails Desktop App**
   - Dedicated LAN protocol (UDP broadcast/mDNS discovery + TLS-encrypted TCP messaging & file streaming) paired with Wails v2, native tray integration, and lightweight vanilla HTML/CSS/JS.
   - *Trade-off:* Does not talk to legacy IP Messenger (port 2425) clients, but unlocks true WhatsApp UX (read ticks, typing indicators, reply quotes, inline previews, persistent groups, encrypted transport) with zero legacy packet limitations.
2. **Approach 2 (Rejected): Legacy IP Messenger Protocol (Port 2425) + Go + Wails**
   - Implements classic IPMsg UDP/TCP 2425 packets.
   - *Trade-off:* Interoperates with old IPMsg clients, but cannot support read receipts, typing indicators, replies, group threads, or modern encryption, and conflicts with existing IPMsg instances on port 2425.
3. **Approach 3 (Rejected): Dual-Mode Protocol (Custom + Port 2425 Bridge)**
   - Runs both protocols side by side.
   - *Trade-off:* Doubles protocol parsing, testing surface, and creates inconsistent UX between legacy and modern peers.

---

## 5. Architecture & Decided Behavior

### 5.1 Peer Identity, Discovery & Persistent Peer List
- **Identity:** On first launch, the app generates a persistent `peer_id` (UUIDv4) and defaults the display name to the OS username/hostname (editable in Settings).
- **Discovery:**
  - **UDP Broadcast:** Periodically broadcasts a `HELLO` presence packet (`peer_id`, `display_name`, TCP `listen_port`, protocol version) on a dedicated UDP port (default `24260`), and sends `BYE` on explicit app quit.
  - **mDNS Fallback:** Local mDNS announcement (`_lanmsg._tcp.local.`) for networks allowing multicast when broadcast is filtered.
  - **Manual IP Add:** Users can add a peer by `IP` (or `IP:port`), triggering a direct TCP handshake.
- **Persistent Offline Peer List:** Every discovered or manually added peer is saved in local SQLite (`peers` table) and **always remains visible in the sidebar** even when offline (showing online green dot vs. grey offline status + last seen timestamp).
- **Sidebar Ordering & Pinning:**
  - Users can **Pin / Unpin** any peer or group chat.
  - List order: **Pinned items first**, then **all remaining peers/groups sorted alphabetically by display name** (case-insensitive), with live search filtering.

### 5.2 Background Lifecycle (Tray / Menu Bar) & Notifications
- **Window Close vs. Quit:** Wails configures `HideWindowOnClose: true`. Clicking `X` hides the window while the Go backend, LAN listener, discovery, and auto-download receiver continue running in the background. Clicking the tray icon (or "Open") restores the window; clicking "Quit" in the tray menu sends `BYE` and exits cleanly.
- **Notifications (All Lifecycle Events):**
  - **Message / File Received:** Native OS desktop notification when window is hidden or unfocused (clicking notification opens the app to that chat), plus optional sound.
  - **Queued:** When sending to an offline peer, show immediate in-app toast/status notification (`Queued — will deliver when <Name> is online`) and clock icon on the message/file.
  - **Sent / Delivered:** Update ticks in real time (`sent` single tick -> `delivered` double grey tick), plus optional subtle notification/toast when previously queued items flush and deliver.
  - **Opened / Read:** When the recipient opens/focuses that conversation, send a `READ` receipt so the sender sees **double blue ticks** and receives an optional "Message opened/read" notification (configurable in Settings so users can keep it on or silence read-toasts if busy).

### 5.3 Messaging, Groups & Broadcast
- **Direct TCP + TLS:** Peer-to-peer connections use length-prefixed JSON frames over TCP wrapped in TLS with an auto-generated self-signed certificate (Trust-On-First-Use / fingerprint tied to `peer_id`, zero user setup).
- **Offline Queuing (Text + Files):** Messages and files sent to an offline peer are stored in a local `outbox` queue in SQLite and automatically delivered when the peer comes back online.
- **1-on-1 Chat Features (v1):** Text messages, emojis, URL auto-linking, reply/quote to prior messages, and live typing indicator.
- **Groups & Broadcast (v1):**
  - **Quick Broadcast:** Select multiple peers (or "All Online") and send a single message/file; delivers into each recipient's 1-on-1 chat (queued for any offline recipients).
  - **LAN Groups:** Create a named group (`group_id`, `group_name`, `member_ids`) that appears in the sidebar (can be pinned and sorted alongside peers). Any message/file sent in the group is fanned out P2P to every member (and queued per offline member). *(Builder call: group membership updates propagate via a `GROUP_SYNC` control message with a monotonic version/timestamp; all existing members keep local group history.)*

### 5.4 Auto-Download & File/Folder Transfer
- **Instant Auto-Download:** As requested, incoming files and folders **auto-download immediately** upon arrival over TCP and save directly to the configured Downloads subfolder (`Downloads/LANMsg/<SenderName>/` or flat `Downloads/LANMsg/`, configurable in Settings) without requiring a manual Accept click.
- **Safety Guardrails (Builder Call):**
  - Incoming filenames/relative folder paths are strictly sanitized (`filepath.Clean` + stripping `..`/drive prefixes) to prevent directory traversal, and duplicate filenames are auto-suffixed (`file (1).ext`).
  - Files are **never auto-executed or auto-opened** on arrival; executable extensions (e.g. `.exe`, `.bat`, `.sh`, `.app`) display a clear warning badge in the chat card before the user chooses to open them from disk.
  - A configurable **Max Auto-Download Size** setting (default generous, e.g. `500 MB`, or `Unlimited` toggle) prevents accidental disk exhaustion.
- **Offline File Queuing & Staging (Builder Call):**
  - When sending a file/folder while a peer is offline, the app copies/stages the payload into `%AppData%\LANMsg\outbox\` (Windows) / `~/Library/Application Support/LANMsg/outbox/` (macOS) so moving or deleting the original file on disk does not break queued delivery. Staged payloads are deleted immediately once delivered to all target recipients or canceled by the sender.
- **Streaming:** Chunked TCP transfer (e.g., 64 KB chunks) with SHA-256 checksum verification, real-time progress bar, and cancel button. Images display an inline thumbnail preview inside the chat bubble.

### 5.5 Local Storage
- Stored in OS standard user data directory (`%AppData%\LANMsg` on Windows, `~/Library/Application Support/LANMsg` on macOS).
- **SQLite (`modernc.org/sqlite`):** Tables for `peers` (including `pinned`, `last_seen`, `ip`, `port`, `cert_fingerprint`), `groups`, `group_members`, `messages` (1-on-1 & group), `transfers`, `outbox`, and `settings`.

### 5.6 UI & Frontend (Wails v2)
- **WhatsApp-Inspired Two-Pane UI:** Light & Dark theme toggle using clean CSS variables.
- **Frontend Stack:** Vanilla HTML/CSS/ES modules embedded via `embed.FS`—zero heavy npm runtime dependencies.
- **Composer:** Multi-line input (Enter to send, Shift+Enter for newline), attachment picker (file/folder), emoji picker, drag-and-drop file overlay, and reply-quote bar.

---

## 6. What's Left to the Builder

- Exact Go package organization (`cmd/`, `internal/discovery`, `internal/transport`, `internal/storage`, `internal/transfer`, `internal/tray`, `internal/app`).
- Exact wire JSON message schemas, framing byte-header format, TCP connection pooling/idle timeouts, and retry backoff timings.
- SQLite schema DDL, migration versioning, and Wails Go-to-JS binding method signatures/event names.
- Exact CSS layout rules, SVG icons, emoji picker data, and build/packaging scripts for Windows (`.exe` / NSIS) and macOS (`.app` / `.dmg`).
