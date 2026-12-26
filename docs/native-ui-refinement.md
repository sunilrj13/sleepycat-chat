# PingBox Native Gio UI Refinement

## Changes in this pass

- Fixed responsive sidebar sizing to calculate in density-independent pixels (dp) consistently. The prior sizing path mixed physical pixels and dp, which caused the sidebar to scale incorrectly on high-DPI displays.
- Kept the sidebar between a 48dp action rail + 220dp list minimum and a 48dp rail + 310dp list maximum, while reserving at least 360dp for the conversation pane.
- Added sizing tests for 1x and 2x DPI, standard windows, compact windows, and safe minimum/maximum bounds.
- Split service/UI event translation into `ui_events.go` and transient notification state/rendering into `ui_notifications.go`.
- Kept rendering components independently organized: sidebar, chat timeline/bubbles, composer, media, modal overlays, reusable widgets, theme/icons, and sizing policy.

## Validation

Run on a machine with the Go toolchain version specified in `go.mod` and dependencies available:

```sh
gofmt -w internal/ui/*.go
go test ./internal/ui/...
go test ./internal/app ./internal/storage ./internal/protocol ./internal/transfer ./internal/discovery ./internal/transport
```

Then run the desktop app at 100%, 150%, and 200% display scaling and resize from the minimum window size to maximized. This project uses Gio native rendering, so final visual parity needs a live desktop screenshot pass in addition to unit tests.
