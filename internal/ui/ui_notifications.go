package ui

import (
	"image"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
)

// Toast is a transient notification at the top-right of the window.
type Toast struct {
	Kind    string // "sent", "queued", "read", "error" (left border colour)
	Title   string
	Body    string
	Expires time.Time
}

// Notification lifecycle and painting are kept separate from the main window.

func (u *UI) toast(kind, title, body string) {
	if title == "" {
		title = "Notification"
	}
	u.toasts = append(u.toasts, Toast{Kind: kind, Title: title, Body: body, Expires: time.Now().Add(3500 * time.Millisecond)})
	if len(u.toasts) > 4 {
		copy(u.toasts, u.toasts[len(u.toasts)-4:])
		u.toasts = u.toasts[:4]
	}
	u.scheduleToastExpiry()
}

func (u *UI) expireToasts(now time.Time) {
	keep := u.toasts[:0]
	for _, t := range u.toasts {
		if now.Before(t.Expires) {
			keep = append(keep, t)
		}
	}
	if len(keep) != len(u.toasts) {
		u.toasts = keep
		u.scheduleToastExpiry()
	}
}

// scheduleToastExpiry requests exactly one redraw when the next toast expires.
// This avoids continuously invalidating Gio frames while a toast is visible.
func (u *UI) scheduleToastExpiry() {
	if u.toastTimer != nil {
		u.toastTimer.Stop()
		u.toastTimer = nil
	}
	if len(u.toasts) == 0 || u.hook.Invalidate == nil {
		return
	}
	next := u.toasts[0].Expires
	for i := 1; i < len(u.toasts); i++ {
		if u.toasts[i].Expires.Before(next) {
			next = u.toasts[i].Expires
		}
	}
	delay := time.Until(next)
	if delay < 0 {
		delay = 0
	}
	u.toastTimer = time.AfterFunc(delay, u.hook.Invalidate)
}

func (u *UI) layoutToasts(gtx layout.Context, win image.Point) {
	x := win.X - gtx.Dp(14)
	y := gtx.Dp(titleBarH) + gtx.Dp(14)
	for i := range u.toasts {
		t := &u.toasts[i]
		c := gtx
		c.Constraints.Max.X = gtx.Dp(280)
		c.Constraints.Min = image.Point{}
		m := op.Record(gtx.Ops)
		dims := toastBody(c, u, t)
		call := m.Stop()
		off := op.Offset(image.Pt(x-dims.Size.X, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		y += dims.Size.Y + gtx.Dp(8)
	}
}

func toastBody(gtx layout.Context, u *UI, t *Toast) layout.Dimensions {
	border := u.pal.Accent
	switch t.Kind {
	case "queued":
		border = u.pal.Warn
	case "read":
		border = u.pal.Tick
	case "error":
		border = u.pal.Danger
	}
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
			fillRRect(gtx, r, 8, u.pal.Panel)
			fillRRect(gtx, image.Rect(0, 0, gtx.Dp(4), r.Max.Y), 8, border)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 8, Bottom: 8, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, u.th, t.Title, 12, u.pal.Text, font.Bold, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: 2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							if t.Body == "" {
								return layout.Dimensions{}
							}
							return label(gtx, u.th, t.Body, 12, u.pal.Text, font.Normal, 0)
						})
					}),
				)
			})
		}),
	)
}
