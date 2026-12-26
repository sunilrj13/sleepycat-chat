# PingBox Native Performance Pass

This pass targets the Gio application (`go run ./cmd/pingbox` / `go build ./cmd/pingbox`). The Wails/WebView entry point remains in the repository and was not redesigned.

## Changes

### UI and idle CPU
- Removed the unconditional frame invalidation while a toast is visible. Toasts now schedule a single redraw for the next expiry instead of continuously asking Gio to render.
- Capped visible toast history at four entries.
- Replaced one sleeping goroutine per typing keystroke with a resettable timer.
- Dropped UI events while the window is hidden in the tray. The `window:shown` event refreshes the sidebar and active conversation from SQLite, avoiding an unbounded hidden-window event queue.
- Stop typing timers and clear transient toast/media state when the window is hidden.

### Memory
- Reduced the decoded image preview LRU from 20 entries to 10.
- Added a decoded-pixel ceiling (20 million pixels) in addition to the compressed-file-size ceiling, protecting the UI from very large image allocations.
- Added a cache generation check so an image decode started before the window was hidden cannot repopulate the cleared cache afterward.
- Removed the forced `FreeOSMemory` call from the native window-hide path. Forcing the runtime to return memory on every hide can add pauses; the normal Go GC remains responsible for reclamation.

### Network lifecycle
- Track accepted inbound TCP sockets and close them when the service context is cancelled. Previously, an idle authenticated connection could remain blocked in `ReadFrame` after shutdown.
- Apply a 10-second deadline to TLS + the initial handshake, then clear it for the authenticated long-lived connection. This prevents incomplete handshakes from pinning goroutines indefinitely.

## What was deliberately not changed
- UDP HELLO discovery remains periodic. It is presence discovery, not message polling.
- TCP connections remain event-driven and pooled.
- SQLite remains single-connection to preserve the existing serialized-write behavior.
- No speculative GC tuning, database durability changes, or protocol changes were introduced without runtime benchmarks.

## Validation

Formatting was applied with `gofmt`. Full `go test ./...`, native compilation, Windows build, and runtime memory/CPU measurements still need to be run on a machine with the Go toolchain specified by `go.mod` (`go 1.27.4`) and the project dependencies available.

Suggested validation:

```sh
gofmt -w internal/ui internal/transport
go test ./...
go build -o PingBox ./cmd/pingbox
```

Then measure idle CPU/RAM in these states: open but idle, hidden in tray, 1:1 chat with a long history, and after opening/closing several image previews. Check network discovery with multiple PingBox clients on the same LAN and verify shutdown while another client is connected.
