// Package ui is Sleepy Cat Chat's pure-Go native interface, built on Gio. It renders
// the same three-region layout as the previous web front end (action rail,
// chat list, conversation) on top of the unchanged internal/app service.
package ui

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	_ "image/png"
	"os"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	gio "gioui.org/app"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"lanmsg/internal/app"
	"lanmsg/internal/config"
	"lanmsg/internal/storage"
	"lanmsg/internal/ui/theme"
)

// Window geometry and the main sizes of the web CSS.
const (
	windowW, windowH       = 750, 600
	windowMinW, windowMinH = 600, 520
	titleBarH              = 36
	railW                  = 48
	sidebarW               = 330 // preferred rail + list column width
	chatHeaderH            = 58
	chatPadX               = 24
	chatPadTop             = 16
	msgGap                 = 6
	pageSize               = 80
	maxPreviewCache        = 16
)

//go:embed assets/icon.png
var iconPNG []byte

// iconOp is the Sleepy Cat Chat logo used by the title bar and the empty state.
var iconOp = func() paint.ImageOp {
	img, _, err := image.Decode(bytes.NewReader(iconPNG))
	if err != nil {
		return paint.ImageOp{}
	}
	return paint.NewImageOp(toRGBA(img))
}()

// Hooks connect the interface to the window lifecycle and the platform.
type Hooks struct {
	// Hide closes the window and keeps Sleepy Cat Chat in the tray.
	Hide func()
	// Minimize, Maximize and Raise act on the visible window.
	Minimize func()
	Maximize func()
	Raise    func()
	// Quit exits the whole application.
	Quit func()
	// Post queues an event for the next frame; safe from any goroutine.
	Post func(ev string, data any)
	// Invalidate requests a new frame; safe from any goroutine.
	Invalidate func()
	// WindowIcon is called once the native window exists.
	WindowIcon func()
}

// posted is an event queued by another goroutine until the next frame.
type posted struct {
	ev   string
	data any
}

// Toast is a transient notification at the top-right of the window.

// UI holds every piece of interface state. It survives window close/reopen:
// the Gio window is recreated, the state is not.
type UI struct {
	svc  *app.Service
	hook Hooks

	mu      sync.Mutex
	pending []posted
	visible atomic.Bool

	th  *material.Theme
	pal theme.Palette

	self     storage.Peer
	settings config.Settings

	items     []app.SidebarItem
	itemsByID map[string]app.SidebarItem
	itemsVer  uint64
	activeID  string

	sb         sidebarState
	chat       chatState
	comp       composerState
	modal      modalState
	media      MediaCache
	toasts     []Toast
	toastTimer *time.Timer

	loadingOlder bool
	// maximized mirrors the window state for the title bar button.
	maximized bool

	// title bar widgets
	titleTag     struct{} // pointer target of the draggable title area
	lastPress    time.Time
	btnMin       WinButton
	btnMax       WinButton
	btnClose     WinButton
	minimized    bool
	windowSize   image.Point
	sidebarWidth int // responsive width for the current frame, in dp
}

// NewUI builds the interface state for svc.
func NewUI(svc *app.Service, hook Hooks) *UI {
	u := &UI{svc: svc, hook: hook, media: NewMediaCache(maxPreviewCache)}
	u.settings = svc.GetSettings()
	u.self = svc.GetSelf()
	u.applyTheme()
	u.sb = newSidebarState()
	u.chat = newChatState()
	u.comp = newComposerState()
	u.modal = newModalState()
	u.btnMin = WinButton{Icon: theme.IconMinimize}
	u.btnMax = WinButton{Icon: theme.IconMaximize}
	u.btnClose = WinButton{Icon: theme.IconClose, Close: true}
	items, _ := svc.GetSidebarItems()
	u.setItems(items)
	return u
}

func (u *UI) applyTheme() {
	u.pal = theme.ForMode(u.settings.Theme, systemDark())
	u.th = theme.NewTheme(u.pal)
}

// Post queues an event; safe from any goroutine.
func (u *UI) Post(ev string, data any) {
	// Do not retain a growing queue of message/progress events while the
	// window is hidden in the tray. The shown event performs a fresh DB load.
	if !u.visible.Load() && ev != "window:shown" {
		return
	}
	u.mu.Lock()
	u.pending = append(u.pending, posted{ev, data})
	u.mu.Unlock()
	u.hook.Invalidate()
}

// toast adds a transient notification, like showToast in the web UI.

// hidden releases per-window state when the window is closed to the tray.
func (u *UI) hidden() {
	u.visible.Store(false)
	u.mu.Lock()
	u.pending = nil
	u.mu.Unlock()
	if u.toastTimer != nil {
		u.toastTimer.Stop()
		u.toastTimer = nil
	}
	u.toasts = nil
	u.comp.stopTyping(u)
	u.media.Clear()
	u.chat.hidden()
	u.comp.emojiOpen = false
	u.chat.moreOpen = false
	u.trimMemoryAsync()
}

func (u *UI) trimMemoryAsync() {
	go func() {
		u.svc.TrimMemory()
		debug.FreeOSMemory()
		trimOSWorkingSet()
	}()
}

// drainEvents applies everything posted since the previous frame.
func (u *UI) drainEvents() {
	u.mu.Lock()
	evs := u.pending
	u.pending = nil
	u.mu.Unlock()
	for _, p := range evs {
		u.applyEvent(p.ev, p.data)
	}
}

// ---------------------------------------------------------------------------
// Frame

// frame draws one frame of the window.
func (u *UI) frame(gtx layout.Context, e gio.FrameEvent) {
	u.drainEvents()
	u.expireToasts(e.Now)
	u.handleGlobalKeys(gtx)

	paint.Fill(gtx.Ops, u.pal.App)
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.layoutTitleBar),
		layout.Flexed(1, u.layoutBody),
	)
	u.layoutOverlays(gtx, dims.Size)
}

func (u *UI) layoutBody(gtx layout.Context) layout.Dimensions {
	u.sidebarWidth = responsiveSidebarWidth(gtx.Constraints.Max.X, gtx.Metric)
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Dp(unit.Dp(u.sidebarWidth))
			gtx.Constraints.Max.X = gtx.Dp(unit.Dp(u.sidebarWidth))
			return u.sb.layout(gtx, u)
		}),
		layout.Flexed(1, u.layoutChatPane),
	)
}

// layoutTitleBar draws the 36dp custom title bar: brand, title, window buttons.
func (u *UI) layoutTitleBar(gtx layout.Context) layout.Dimensions {
	h := gtx.Dp(titleBarH)
	w := gtx.Constraints.Max.X
	fillRect(gtx, image.Rect(0, 0, w, h), u.pal.Header)
	controls := gtx.Dp(132)
	dragW := w - controls
	if dragW < 0 {
		dragW = 0
	}

	if u.btnClose.Clickable.Clicked(gtx) {
		u.hook.Hide()
	}
	if u.btnMin.Clickable.Clicked(gtx) {
		u.hook.Minimize()
	}
	if u.btnMax.Clickable.Clicked(gtx) {
		u.hook.Maximize()
	}

	dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			dragAreaW := gtx.Constraints.Min.X
			// The brand area and empty space drag the window; a double click maximizes it.
			area := clip.Rect(image.Rect(0, 0, dragAreaW, h)).Push(gtx.Ops)
			system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
			event.Op(gtx.Ops, &u.titleTag)
			area.Pop()
			for {
				ev, ok := gtx.Event(pointer.Filter{Target: &u.titleTag, Kinds: pointer.Press})
				if !ok {
					break
				}
				pe, ok := ev.(pointer.Event)
				if !ok || pe.Source != pointer.Mouse {
					continue
				}
				if time.Now().Sub(u.lastPress) < 500*time.Millisecond {
					u.hook.Maximize()
					u.lastPress = time.Time{}
				} else {
					u.lastPress = time.Now()
				}
			}
			cgtx := gtx
			cgtx.Constraints = layout.Exact(image.Pt(dragAreaW, h))
			layout.W.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = 0
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: 12, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return paintImageFit(gtx, iconOp, 20)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, u.th, "Sleepy Cat Chat", 13, u.pal.Text, font.Bold, 1)
					}),
				)
			})
			return layout.Dimensions{Size: image.Pt(dragAreaW, h)}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.btnMin.Layout(gtx, u.pal) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.btnMax.Layout(gtx, u.pal) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.btnClose.Layout(gtx, u.pal) }),
	)
	b := max(1, gtx.Dp(1))
	fillRect(gtx, image.Rect(0, h-b, w, h), u.pal.Border)
	return dims
}

// handleGlobalKeys processes shortcuts that work regardless of focus.
func (u *UI) handleGlobalKeys(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(key.Filter{Required: key.ModShortcut, Name: key.Name("F")})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			u.openSearch(u.activeID == "")
		}
	}
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			u.dismissTopmost()
		}
	}
}

// openSearch shows the message search panel; allChats selects the "All chats"
// scope, as the Ctrl+F handler and the two search buttons do on the web.
func (u *UI) openSearch(allChats bool) { u.modal.openSearch(u, allChats) }

// dismissTopmost closes the topmost transient layer (Esc).
func (u *UI) dismissTopmost() { u.modal.dismissTopmost(u) }

// layoutOverlays draws the drop overlay, the open dialog and the toasts, in
// that z-order, over the whole window.
func (u *UI) layoutOverlays(gtx layout.Context, win image.Point) {
	if u.comp.dropping {
		r := image.Rect(gtx.Dp(unit.Dp(u.sidebarWidth)), gtx.Dp(titleBarH), win.X, win.Y)
		fillRect(gtx, r, color.NRGBA{A: 0x38, R: 0x00, G: 0xa8, B: 0x84})
		box := image.Rect(0, 0, gtx.Dp(168), gtx.Dp(66))
		cx, cy := r.Min.X+(r.Dx()-box.Dx())/2, r.Min.Y+(r.Dy()-box.Dy())/2
		box = box.Add(image.Pt(cx, cy))
		fillRRect(gtx, box, 12, u.pal.Panel)
		strokeRRect(gtx, box, 12, 2, u.pal.Accent)
		layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, u.th, "Drop to send", 14, u.pal.Text, font.Bold, 1)
		})
	}
	u.modal.layout(gtx, u, win)
	u.layoutToasts(gtx, win)
}

// layoutToasts stacks live toasts at the top-right corner.

// toastBody is one toast: panel card with a 4px coloured left border.

// ---------------------------------------------------------------------------
// Shell

// Shell owns the Gio window around a running service. Closing the window only
// destroys the gio.Window; the tray and the service keep running, and tray
// "Open Sleepy Cat Chat" or a second launch recreates the window.
type Shell struct {
	svc     *app.Service
	dataDir string
	ui      *UI
	trayEnd func()

	mu        sync.Mutex
	win       *gio.Window
	showReq   bool
	maximized bool
	invTimer  *time.Timer
	invQueued bool

	showCh   chan struct{}
	quitting atomic.Bool
	release  func()
	ops      op.Ops
}

// NewShell wires the service, the interface and the window lifecycle.
func NewShell(svc *app.Service, dataDir string) *Shell {
	s := &Shell{svc: svc, dataDir: dataDir, showCh: make(chan struct{}, 1)}
	s.ui = NewUI(svc, Hooks{
		Hide:       s.Hide,
		Minimize:   s.Minimize,
		Maximize:   s.Maximize,
		Raise:      s.Raise,
		Quit:       s.Quit,
		Invalidate: s.invalidate,
	})
	s.ui.hook.Post = s.ui.Post
	return s
}

// SetTrayEnd installs the tray shutdown function called on Quit.
func (s *Shell) SetTrayEnd(fn func()) { s.trayEnd = fn }

// SetWindowIconHook installs the platform icon setter, called when the native
// window exists.
func (s *Shell) SetWindowIconHook(fn func()) { s.ui.hook.WindowIcon = fn }

// Run shows the window and blocks until Quit. It must be called from main.
func (s *Shell) Run() {
	go s.loop()
	s.Show()
	gio.Main()
}

// Show opens the window if it is hidden, otherwise brings it to the front.
func (s *Shell) Show() {
	if s.quitting.Load() {
		return
	}
	s.mu.Lock()
	w := s.win
	if w == nil {
		s.showReq = true
	}
	s.mu.Unlock()
	select {
	case s.showCh <- struct{}{}:
	default:
	}
	if w != nil {
		w.Perform(system.ActionRaise)
		w.Invalidate()
	}
}

// Hide closes the window and leaves Sleepy Cat Chat running in the tray.
func (s *Shell) Hide() {
	s.mu.Lock()
	w := s.win
	s.win = nil
	s.mu.Unlock()
	if w == nil {
		return
	}
	s.svc.SetWindowFocused(false)
	w.Perform(system.ActionClose)
	w.Invalidate()
}

// Minimize, Maximize and Raise act on the visible window.
func (s *Shell) Minimize() { s.perform(system.ActionMinimize) }

func (s *Shell) Maximize() {
	s.mu.Lock()
	max := s.maximized
	s.mu.Unlock()
	if max {
		s.perform(system.ActionUnmaximize)
	} else {
		s.perform(system.ActionMaximize)
	}
}

func (s *Shell) Raise() { s.perform(system.ActionRaise) }

func (s *Shell) perform(a system.Action) {
	s.mu.Lock()
	w := s.win
	s.mu.Unlock()
	if w != nil {
		w.Perform(a)
		w.Invalidate()
	}
}

// Quit stops the service, the tray and the process.
func (s *Shell) Quit() {
	if !s.quitting.CompareAndSwap(false, true) {
		return
	}
	s.mu.Lock()
	w := s.win
	rel := s.release
	s.mu.Unlock()
	if w != nil {
		w.Perform(system.ActionClose)
		w.Invalidate()
	}
	s.svc.Shutdown()
	if s.trayEnd != nil {
		s.trayEnd()
	}
	if rel != nil {
		rel()
	}
	os.Exit(0)
}

// SetRelease installs the single-instance release function called on Quit.
func (s *Shell) SetRelease(fn func()) {
	s.mu.Lock()
	s.release = fn
	s.mu.Unlock()
}

// loop opens windows as requested until the process quits.
func (s *Shell) loop() {
	for {
		s.mu.Lock()
		show := s.showReq
		s.showReq = false
		s.mu.Unlock()
		if !show {
			<-s.showCh
			continue
		}
		if s.quitting.Load() {
			return
		}
		s.runWindow()
	}
}

// runWindow creates a window and pumps its events until it is closed.
func (s *Shell) runWindow() {
	w := new(gio.Window)
	w.Option(gio.Title("Sleepy Cat Chat"), gio.Size(windowW, windowH), gio.MinSize(windowMinW, windowMinH), gio.Decorated(false))
	s.mu.Lock()
	s.win = w
	s.mu.Unlock()
	u := s.ui
	u.visible.Store(true)
	ops := &s.ops
	for {
		ev := w.Event()
		switch e := ev.(type) {
		case gio.FrameEvent:
			gtx := gio.NewContext(ops, e)
			u.frame(gtx, e)
			e.Frame(gtx.Ops)
		case gio.ViewEvent:
			if e.Valid() {
				if u.hook.WindowIcon != nil {
					u.hook.WindowIcon()
				}
				u.Post("window:shown", nil)
			}
		case gio.ConfigEvent:
			s.mu.Lock()
			s.maximized = e.Config.Mode == gio.Maximized
			s.mu.Unlock()
			u.maximized = e.Config.Mode == gio.Maximized
			focused := e.Config.Focused && e.Config.Mode != gio.Minimized
			s.svc.SetWindowFocused(focused)
			if e.Config.Mode == gio.Minimized {
				u.trimMemoryAsync()
			}
			if focused && u.activeID != "" {
				s.svc.MarkAsRead(u.activeID)
			}
		case gio.DestroyEvent:
			s.mu.Lock()
			if s.win == w {
				s.win = nil
			}
			s.mu.Unlock()
			u.hidden()
			return
		}
	}
}

// invalidate requests a frame on the visible window, coalescing rapid bursts
// to at most one redraw every 16ms (~60 FPS) to avoid excessive CPU/GPU usage.
func (s *Shell) invalidate() {
	s.mu.Lock()
	w := s.win
	if w == nil || s.invQueued {
		s.mu.Unlock()
		return
	}
	s.invQueued = true
	if s.invTimer == nil {
		s.invTimer = time.AfterFunc(16*time.Millisecond, func() {
			s.mu.Lock()
			s.invQueued = false
			win := s.win
			s.mu.Unlock()
			if win != nil {
				win.Invalidate()
			}
		})
	} else {
		s.invTimer.Reset(16 * time.Millisecond)
	}
	s.mu.Unlock()
}

// NotifyEvent forwards a service event to the interface.
func (s *Shell) NotifyEvent(ev string, data any) { s.ui.Post(ev, data) }

// UI returns the interface state (for tests and tooling).
func (s *Shell) UI() *UI { return s.ui }
