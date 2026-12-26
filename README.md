# Sleepy Cat Chat

Lightweight, pure-Go native LAN messenger built with [Gio](https://gioui.org/) for **Windows** and **macOS**. Discover nearby computers on your local network automatically and chat, paste screenshots, or share large files/folders over TOFU-verified TLS with zero cloud servers or accounts required.

## Features

- **Automatic LAN Discovery & Manual IP Connect** — UDP broadcast discovery on the local subnet plus one-click connect by IP.
- **TOFU-Verified TLS + SQLite Persistence** — Self-signed per-device certificates pinned on first contact (inspectable and resettable from Peer Info), encrypted transport, and local message history.
- **Group Chats & Broadcasts** — Create/rename groups, manage members, leave groups, or send quick broadcasts to selected/online peers.
- **Office-Ready Screenshot & File Sharing**
  - Paste screenshots, copied files, or text directly with `Ctrl+V` / `Win+V` (`Cmd+V` on macOS) or drag-and-drop.
  - WhatsApp-style image lightbox preview with cursor-anchored zoom (`Ctrl+Scroll`, touchpad pinch, `Ctrl++`/`-`/`0`/`1`, `-`/`+`/`Fit`/`100%`), drag-to-pan, one-click `Copy`, `Save`, `Open`, and `←`/`→` gallery navigation.
  - Folder and large file transfers with progress, cancellation, and executable warning badges.
- **Everyday Chat UX** — Reply, edit sent messages, delete (for me / for everyone), forward, emoji picker & quick reactions, per-chat drafts, message search (`Ctrl+F` / `Cmd+F`), date separators, jump-to-latest button, unread tray icon notifications, and light/dark/system themes.

## Building from Source

### Prerequisites

- Go (matching `go.mod`)
- **Windows:** Go toolchain (pure-Go UI; no WebView2 or Node.js required)
- **macOS:** Xcode Command Line Tools (`xcode-select --install`) for Cocoa/Metal/AppKit cgo bindings

### Windows

```powershell
# Portable executable (Sleepy Cat Chat.exe)
./scripts/build-windows.ps1

# Windows Installer (SleepyCatChat-v1.0.1-Windows-x64-Installer.exe)
./scripts/build-installer.ps1
```

### macOS

```bash
# Universal (Apple Silicon + Intel) .app bundle and .dmg installer
bash scripts/build-macos.sh
```

To build only a single architecture on macOS:

```bash
MACOS_ARCH=arm64 VERSION=1.0.1 bash scripts/build-macos.sh
```

## Running Tests

```bash
go test -count=1 ./...
```

## Automated Cross-Platform Releases

GitHub Actions workflows in [`.github/workflows/`](.github/workflows):
- [`ci.yml`](.github/workflows/ci.yml) runs `go test` and builds artifacts on both `windows-latest` and `macos-latest` for `dev`/`next`/`main` pushes and PRs into `main`/`next`/`release`.
- [`release.yml`](.github/workflows/release.yml) builds and publishes Windows (`.exe` + `Setup.exe`) and macOS Universal (`.dmg`) assets from the **`release`** branch whenever changes land on `release` (or via manual dispatch).

## Author

**Aarambh Joshi** — *World's Okayest Developer*

## License

[MIT](LICENSE)
