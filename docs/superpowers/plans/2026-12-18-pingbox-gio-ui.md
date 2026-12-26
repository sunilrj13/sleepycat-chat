# PingBox Pure-Go Gio UI Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (inline phase-wise execution, no subagents per user preference). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the Wails/WebView2 frontend with a pure-Go GPU-accelerated **Gio (`gioui.org`)** native desktop UI on a separate `feat/gio-ui` branch, achieving ~13–15 MB binary size, ~20–35 MB active RAM (~15 MB in tray), `widget.Selectable` bubble text selection, and crisp color Twemoji reactions/pickers while reusing 100% of `internal/*` backend packages.

**Architecture:** `internal/app.Service` remains the single backend coordinator (LAN discovery, TOFU TLS/TCP transport, SQLite persistence, auto-download, groups, broadcast, autostart, tray). A new `internal/ui` package renders the WhatsApp-style three-region layout (`48px` left action rail + sidebar list/footer + chat pane) using `gioui.org`, embedded Twemoji PNGs, `ncruces/zenity` native file pickers, and `golang.design/x/clipboard` for `Ctrl+V` image pasting. Closing the window destroys the `app.Window` surface (releasing GPU/window RAM to ~15 MB in tray) and tray `Open` spawns a fresh `app.Window` bound to the running `Service`.

**Tech Stack:** Go `1.27+`, `gioui.org`, `github.com/ncruces/zenity`, `golang.design/x/clipboard`, `fyne.io/systray`, existing `internal/*` packages.

**Base Branch:** `feat/lan-messenger` (kept untouched as working Wails backup; all Gio work happens on `feat/gio-ui`).

## Global Constraints

- **Backend Reuse:** Do not rewrite or break `internal/config`, `internal/protocol`, `internal/storage`, `internal/transfer`, `internal/discovery`, `internal/transport`, `internal/notify`, `internal/autostart`, or `internal/tray`.
- **Zero WebView:** Remove Wails/WebView2 from the binary entry point (`cmd/pingbox/main.go`); zero `msedgewebview2.exe` processes at runtime.
- **Cross-Platform:** Compiles cleanly on both Windows (`amd64`, zero CGO) and macOS (`arm64` / `amd64`).
- **Voice Notes Excluded:** Omit audio recording/playback from the Gio UI per user decision; keep `Ctrl+V` screenshot paste, grouped pending attachments, infinite upward scroll, reactions, selectable text, code cards, search, status, nicknames, mute, export, autostart, and tray unread badge.

## Review Focus

- **Recreating `app.Window` on Tray Reopen:** Closing a Gio window must only tear down the `app.Window` goroutine without exiting the Go process or calling `Service.Shutdown()`; clicking tray `Open` or triggering single-instance wakeup must cleanly open a new `app.Window` showing the live `Service` state (Task 3).
- **Clipboard Image Paste vs. Text Paste (`Ctrl+V`):** Pressing `Ctrl+V` in the composer must inspect `clipboard.Read(clipboard.FmtImage)` first—staging a PNG into the grouped pending bar if an image is present, otherwise falling through to normal text paste (Task 6).
- **Selectable Text vs. Bubble Clicks/Scroll:** `widget.Selectable` inside chat bubbles must allow mouse drag selection and `Ctrl+C` without swallowing mouse-wheel scroll events in the message timeline (Task 5).
- **Color Emoji Fallback:** Embedded Twemoji PNGs must render cleanly inside both the emoji picker, reaction pills, and inline message text runs on Windows and macOS without monochrome glyphs (Task 1 & Task 5).
- **DPI & Minimum Window Sizing:** Frameless custom titlebar + sidebar widths (`48px` rail + `270px` list) must scale cleanly with Gio `unit.Dp` on 100%–200% Windows/macOS DPI displays (Task 2 & Task 4).

---

### Task 1: Branch Setup, Gio Dependencies & Embedded Twemoji Assets

**Files:**
- Create: `internal/ui/emoji/emoji.go`
- Create: `internal/ui/emoji/assets/*.png` (16 crisp `32x32` PNG emojis)
- Test: `internal/ui/emoji/emoji_test.go`

**Interfaces:**
- Consumes: Standard `embed`, `image/png`.
- Produces:
  - `var Supported []Entry` (`Glyph string`, `Name string`, `PNG []byte`)
  - `func Lookup(glyph string) (image.Image, bool)`
  - `func SplitRuns(text string) []Run` (`Text string`, `Emoji string`)

- [ ] **Step 1: Create `feat/gio-ui` branch and install Gio packages**

Run: `git checkout -b feat/gio-ui; go get gioui.org@latest github.com/ncruces/zenity@latest golang.design/x/clipboard@latest`
Expected: Switched to `feat/gio-ui` and updated `go.mod` / `go.sum`.

- [ ] **Step 2: Write failing tests in `internal/ui/emoji/emoji_test.go`**

Test `Lookup("👍")` returns decoded `image.Image` and `SplitRuns("nice 👍 work ❤️")` splits text and supported color emoji glyphs in exact order.

- [ ] **Step 3: Run test to verify it fails**

Run: `go test ./internal/ui/emoji -v`
Expected: FAIL (package/symbols undefined).

- [ ] **Step 4: Fetch/generate 16 crisp `32x32` Twemoji PNGs and implement `internal/ui/emoji/emoji.go`**

Embed the 16 PNGs (`👍`, `❤️`, `😂`, `🔥`, `😀`, `🙏`, `🎉`, `🚀`, `👏`, `😮`, `😢`, `🤝`, `📎`, `📁`, `✅`, `🕒`) via `//go:embed assets/*.png`, decode once in `init()`, and implement `Lookup` + `SplitRuns`.

- [ ] **Step 5: Run tests to verify pass and commit**

Run: `go test ./internal/ui/emoji -v`
Expected: PASS.
```bash
git add go.mod go.sum internal/ui/emoji/
git commit -m "feat(ui): add Gio dependencies and embedded color emoji PNG sprites"
```

---

### Task 2: Theme Palette, Custom Vector Icons & Layout Primitives

**Files:**
- Create: `internal/ui/theme/theme.go`
- Create: `internal/ui/theme/icons.go`
- Test: `internal/ui/theme/theme_test.go`

**Interfaces:**
- Consumes: `gioui.org/unit`, `gioui.org/widget/material`, `image/color`.
- Produces:
  - `type Palette struct` (WhatsApp light/dark surface, header, chat background, incoming/outgoing bubble, border, text primary/muted, teal `#00A884`, blue tick `#53BDEB`, danger `#EF4444`)
  - `func ForMode(mode string, osDark bool) Palette`
  - `func NewTheme(p Palette) *material.Theme`
  - Vector icon painters/widgets (`IconGroup`, `IconBroadcast`, `IconAddPeer`, `IconSearch`, `IconSettings`, `IconPin`, `IconMute`, `IconFolder`, `IconFile`, `IconPaperclip`, `IconEmoji`, `IconSend`, `IconCopy`, `IconReply`, `IconForward`, `IconTrash`, `IconClose`, `IconMinimize`, `IconMaximize`)

- [ ] **Step 1: Write failing tests in `internal/ui/theme/theme_test.go`**

Verify `ForMode("dark", false)` returns dark palette (`#0B141A` chat bg), `ForMode("light", true)` returns light palette (`#EFEAE2` chat bg), and `ForMode("system", true)` follows `osDark`.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/ui/theme -v`
Expected: FAIL.

- [ ] **Step 3: Implement `theme.go` and `icons.go`**

Define exact WhatsApp colors matching the existing design and vector `clip.Path` / `widget.Icon` helpers at `18dp` consistent size.

- [ ] **Step 4: Run tests to verify pass and commit**

Run: `go test ./internal/ui/theme -v`
Expected: PASS.
```bash
git add internal/ui/theme/
git commit -m "feat(ui): add WhatsApp light/dark theme palette and vector icon primitives"
```

---

### Task 3: Single-Instance Wakeup, Window Lifecycle & `cmd/pingbox/main.go`

**Files:**
- Create: `internal/ui/instance.go`
- Create: `internal/ui/app_window.go` (initial shell with frameless custom titlebar + PingBox icon + Min/Max/Hide-to-Tray)
- Create: `cmd/pingbox/main.go` (plus `winicon_windows.go` / `winicon_other.go` copied/shared from `cmd/lanmsg`)
- Test: `internal/ui/instance_test.go`

**Interfaces:**
- Consumes: `internal/app.Service`, `internal/config`, `internal/tray`, `gioui.org/app`.
- Produces:
  - `func AcquireSingleInstance(dataDir string, onWake func()) (release func(), alreadyRunning bool)`
  - `type Shell struct` (`NewShell(svc *app.Service) *Shell`, `Show()`, `Hide()`, `NotifyEvent(ev string, data any)`)
  - Runnable `cmd/pingbox` binary that opens a frameless Gio window with PingBox icon, destroys only the `app.Window` on Close/Hide (keeping tray + `Service` alive), and recreates `app.Window` on tray `Open` or second-instance wakeup.

- [ ] **Step 1: Write failing test in `internal/ui/instance_test.go`**

Test `AcquireSingleInstance`: first instance succeeds (`alreadyRunning == false`); second call on same `dataDir` returns `alreadyRunning == true` and invokes first instance's `onWake` callback.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/ui -v`
Expected: FAIL.

- [ ] **Step 3: Implement `instance.go`, `app_window.go` shell, and `cmd/pingbox/main.go`**

Use a loopback TCP lock listener (`127.0.0.1:0`, port written to `dataDir/instance.port`) so a second launch sends `"SHOW\n"` and exits cleanly. Wire `tray.Setup(shell.Show, quitAll)` and `app.Service` event emitter to `shell.NotifyEvent` (calling `window.Invalidate()` when an active window is open).

- [ ] **Step 4: Run tests & build `cmd/pingbox`, then commit**

Run: `go test ./internal/ui -v; go build ./cmd/pingbox`
Expected: PASS and compiles cleanly.
```bash
git add internal/ui/ cmd/pingbox/
git commit -m "feat(ui): add single-instance wakeup, tray lifecycle, and Gio window shell"
```

---

### Task 4: Left Action Rail, Sidebar List (Pinned + Alphabetical + Filters + Self) & Profile Footer

**Files:**
- Create: `internal/ui/sidebar.go`
- Test: `internal/ui/sidebar_test.go`

**Interfaces:**
- Consumes: `internal/app.SidebarItem`, `internal/ui/theme`.
- Produces:
  - `type SidebarState struct`
  - `func FilterSidebarItems(items []app.SidebarItem, query, tab string) []app.SidebarItem`
  - `func (s *SidebarState) Layout(gtx layout.Context, pal theme.Palette, th *material.Theme, actions SidebarCallbacks) layout.Dimensions`

- [ ] **Step 1: Write failing test in `internal/ui/sidebar_test.go`**

Test `FilterSidebarItems` across `"all"`, `"online"`, `"unread"` tabs and name/nickname/IP search queries, ensuring `(You)` self item and pinned ordering stay intact.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/ui -v`
Expected: FAIL.

- [ ] **Step 3: Implement `internal/ui/sidebar.go`**

Render `48dp` left rail (Groups, Broadcast, Add IP, Search at top; Settings at bottom), search input + `All`/`Online`/`Unread` filter pills, `widget.List` of peer/group rows (avatar + online green dot + name + `(You)` + snippet + time + mute/pin/unread badge), and bottom profile footer (`LC · Name · Status` selector).

- [ ] **Step 4: Run tests to verify pass and commit**

Run: `go test ./internal/ui -v`
Expected: PASS.
```bash
git add internal/ui/sidebar.go internal/ui/sidebar_test.go
git commit -m "feat(ui): implement Gio vertical rail, sidebar filters, peer list, and footer"
```

---

### Task 5: Chat Timeline, Selectable Text Bubbles, Code Cards, Reactions & Infinite Upward Scroll

**Files:**
- Create: `internal/ui/chat.go`
- Test: `internal/ui/chat_test.go`

**Interfaces:**
- Consumes: `internal/app.MessageView`, `internal/ui/emoji`, `internal/ui/theme`.
- Produces:
  - `func ExtractCodeBlock(body string) (string, bool)`
  - `type ChatPaneState struct`
  - `func (c *ChatPaneState) Layout(gtx layout.Context, pal theme.Palette, th *material.Theme, cb ChatCallbacks) layout.Dimensions`

- [ ] **Step 1: Write failing test in `internal/ui/chat_test.go`**

Test `ExtractCodeBlock` for fenced ```` ```go ... ``` ```` and multi-line error logs vs. plain messages.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/ui -v`
Expected: FAIL.

- [ ] **Step 3: Implement `internal/ui/chat.go`**

Render active chat header (avatar, name, IP/status/typing, Search/Pin/Mute/Downloads/More menu), `widget.List` with **automatic upward infinite scroll** (`First == 0 && Offset <= 80` triggers `GetMessagesPage`), incoming/outgoing bubbles using `widget.Selectable` for drag-select + `Ctrl+C`, Twemoji color emoji runs, reply-quote box, monospace code cards with Copy button, status ticks (`clock`, `✓`, `✓✓`, blue `✓✓`), hover action bar (`React`, `Reply`, `Forward`, `Copy`, `Delete`), and Twemoji reaction pills.

- [ ] **Step 4: Run tests to verify pass and commit**

Run: `go test ./internal/ui -v`
Expected: PASS.
```bash
git add internal/ui/chat.go internal/ui/chat_test.go
git commit -m "feat(ui): implement Gio chat timeline, selectable bubbles, Twemoji reactions, and infinite scroll"
```

---

### Task 6: Composer, Grouped Pending Attachments, `Ctrl+V` Image Paste, Drag-Drop & Image Lightbox

**Files:**
- Create: `internal/ui/composer.go`
- Create: `internal/ui/media.go`
- Test: `internal/ui/composer_test.go`

**Interfaces:**
- Consumes: `golang.design/x/clipboard`, `github.com/ncruces/zenity`, `internal/app.Service`, `internal/ui/emoji`.
- Produces:
  - `type PendingAttachment struct` (`Kind`, `FileName`, `Path`, `PNGBytes`, `Thumb image.Image`)
  - `type MediaCache struct` (LRU max 20 decoded `paint.ImageOp` textures, cleared on window close)
  - `type ComposerState struct` (`Pending []PendingAttachment`, `ReplyTo *app.MessageView`)
  - `func (m *MediaCache) Get(transferID, localPath string) (paint.ImageOp, bool)`
  - `func (c *ComposerState) Layout(...)`

- [ ] **Step 1: Write failing test in `internal/ui/composer_test.go`**

Test `MediaCache` LRU eviction caps cleanly at 20 entries and `Clear()` empties all cached textures.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/ui -v`
Expected: FAIL.

- [ ] **Step 3: Implement `media.go` and `composer.go`**

Implement `MediaCache` (decoding `.png`/`.jpg`/`.gif`/`.webp` up to 20 MB directly from `tr.LocalPath`—no base64 overhead needed in pure Go!), inline file/folder cards with progress bars & executable warning badge, image lightbox modal, `Ctrl+V` image check via `clipboard.Read(clipboard.FmtImage)` staging PNGs into `Pending`, `zenity` multi-file/folder pickers staging into `Pending`, drag-and-drop `transfer.DataEvent` handling, Twemoji emoji picker popup, and batched Send (`Enter` or Send button).

- [ ] **Step 4: Run tests to verify pass and commit**

Run: `go test ./internal/ui -v`
Expected: PASS.
```bash
git add internal/ui/composer.go internal/ui/media.go internal/ui/composer_test.go
git commit -m "feat(ui): implement Gio composer, Ctrl+V screenshot staging, file drops, and media cache"
```

---

### Task 7: Modals, `Ctrl+F` Search Panel, Nickname, Forward, Delete, Settings & Toasts

**Files:**
- Create: `internal/ui/modals.go`
- Modify: `internal/ui/app_window.go` (wire all modal overlays, `Ctrl+F` shortcut, and toast stack)

**Interfaces:**
- Consumes: `internal/app.Service`, `internal/ui/theme`.
- Produces:
  - Modal overlays: Add IP, Create Group, Quick Broadcast, Forward Message, Delete Confirmation (`Delete for me` / `Delete for everyone`), Set Nickname, Message Search (`In this chat` / `All chats`), Settings (`DisplayName`, `Status`, `Theme`, `DownloadDir`, `MaxAutoDownloadMB`, `LaunchAtLogin`, `ReadReceipts`, `NotifySound`, `NotifyOnRead`), and auto-expiring Toast stack.

- [ ] **Step 1: Implement `internal/ui/modals.go` and wire into `app_window.go`**

Implement clean keyboard-dismissible (`Esc`) backdrop modals matching light/dark palette and hook every modal form submission to `app.Service`.

- [ ] **Step 2: Verify compilation and all tests**

Run: `go test -count=1 ./...; go vet ./...`
Expected: All packages PASS with zero vet warnings.

- [ ] **Step 3: Commit**

```bash
git add internal/ui/
git commit -m "feat(ui): implement Gio modals, Ctrl+F search, settings, and toast notifications"
```

---

### Task 8: Build Scripts, Windows/macOS Packaging, Binary Size & RAM Verification

**Files:**
- Modify: `scripts/build-windows.ps1`
- Modify: `scripts/build-macos.sh`
- Copy/link `cmd/pingbox/rsrc_windows_*.syso` (embedded `#1` & `#3` PingBox `.ico`)

**Interfaces:**
- Produces: Stripped `build/bin/PingBox.exe` (`-trimpath -ldflags="-s -w -H windowsgui"`) and macOS `.app` build script targeting `./cmd/pingbox`.

- [ ] **Step 1: Update `scripts/build-windows.ps1` and `scripts/build-macos.sh` to build `./cmd/pingbox`**

Include icon embedding for Windows (`.syso`) and macOS `.app` Info.plist/icns bundling instructions.

- [ ] **Step 2: Run full verification suite and build `build/bin/PingBox.exe`**

Run: `go test -count=1 ./...; go vet ./...; go build -trimpath -ldflags="-s -w -H windowsgui" -o build/bin/PingBox.exe ./cmd/pingbox`
Verify binary size (`build/bin/PingBox.exe`), launch briefly to verify zero runtime panic and clean RAM usage (`Get-Process PingBox`), then stop test instance cleanly.

- [ ] **Step 3: Commit and run final self-review**

```bash
git add scripts/ cmd/pingbox/
git commit -m "build: target pure-Go Gio PingBox binary in Windows and macOS scripts"
```

---

## Self-Review Check
- **Backup safety:** `feat/lan-messenger` (working Wails build) stays completely intact; all Gio work lives on `feat/gio-ui`.
- **Feature parity (minus voice notes):** Self `(You)` chat, pinned + alphabetical peers, offline peers, status, nicknames, mute, `All`/`Online`/`Unread` tabs, `Ctrl+V` grouped screenshot staging, drag-drop, auto-download, `widget.Selectable` text, Twemoji color reactions & emoji picker, code cards, `Ctrl+F` search, export/clear, autostart, and tray unread badge are all covered across Tasks 1–8.
