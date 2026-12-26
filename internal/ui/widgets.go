package ui

import (
	"image"
	"image/color"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"lanmsg/internal/ui/theme"
)

// white is the text colour on accent backgrounds.
var white = color.NRGBA{A: 0xff, R: 0xff, G: 0xff, B: 0xff}

// fillRect paints a solid rectangle at the current transform origin.
func fillRect(gtx layout.Context, r image.Rectangle, col color.NRGBA) {
	paint.FillShape(gtx.Ops, col, clip.Rect(r).Op())
}

// fillRRect paints a rounded rectangle (radius 0 means square corners),
// clamping the corner radius to half the shorter side because Gio's
// clip.UniformRRect does not clamp oversized radii.
func fillRRect(gtx layout.Context, r image.Rectangle, radius unit.Dp, col color.NRGBA) {
	if r.Dx() <= 0 || r.Dy() <= 0 {
		return
	}
	rad := gtx.Dp(radius)
	if maxR := min(r.Dx(), r.Dy()) / 2; rad > maxR {
		rad = maxR
	}
	rr := clip.UniformRRect(r, rad)
	paint.FillShape(gtx.Ops, col, rr.Op(gtx.Ops))
}

// strokeRRect outlines a rounded rectangle cleanly inside r.
func strokeRRect(gtx layout.Context, r image.Rectangle, radius, width unit.Dp, col color.NRGBA) {
	if r.Dx() <= 0 || r.Dy() <= 0 {
		return
	}
	w := gtx.Dp(width)
	if w <= 0 {
		w = 1
	}
	if r.Dx() <= w || r.Dy() <= w {
		return
	}
	half := float32(w) / 2
	rad := gtx.Dp(radius)
	dx, dy := r.Dx()-w, r.Dy()-w
	if maxR := min(dx, dy) / 2; rad > maxR {
		rad = maxR
	}
	off := op.Affine(f32.Affine2D{}.Offset(f32.Pt(float32(r.Min.X)+half, float32(r.Min.Y)+half))).Push(gtx.Ops)
	rr := clip.UniformRRect(image.Rect(0, 0, dx, dy), rad)
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(w)}.Op())
	off.Pop()
}

// fillCircle paints a circle centred at the rectangle's centre.
func fillCircle(gtx layout.Context, r image.Rectangle, col color.NRGBA) {
	paint.FillShape(gtx.Ops, col, clip.Ellipse(r).Op(gtx.Ops))
}

// label paints a single-run label with the UI font. MaxLines 0 means no limit.
func label(gtx layout.Context, th *material.Theme, txt string, size unit.Sp, col color.NRGBA, weight font.Weight, maxLines int) layout.Dimensions {
	return labelFont(gtx, th, txt, size, col, theme.Font(weight), maxLines)
}

// labelFont paints a label with an explicit font (for italic text).
func labelFont(gtx layout.Context, th *material.Theme, txt string, size unit.Sp, col color.NRGBA, f font.Font, maxLines int) layout.Dimensions {
	// Reset Min.Y so parent Flex/Direction containers vertically center the text
	// instead of letting material.Label draw it pinned to the top edge.
	gtx.Constraints.Min.Y = 0
	l := material.Label(th, size, txt)
	l.Font = f
	l.Color = col
	l.MaxLines = maxLines
	if maxLines > 0 {
		l.Truncator = "…"
	}
	return l.Layout(gtx)
}

// labelMono paints a label in the monospace font.
func labelMono(gtx layout.Context, th *material.Theme, txt string, size unit.Sp, col color.NRGBA) layout.Dimensions {
	gtx.Constraints.Min.Y = 0
	l := material.Label(th, size, txt)
	l.Font = theme.MonoFont()
	l.Color = col
	return l.Layout(gtx)
}

// passClickable lays out a clickable whose input area passes events through,
// so a scrollable list underneath still receives the press.
func passClickable(gtx layout.Context, c *widget.Clickable, content func(gtx layout.Context) layout.Dimensions) layout.Dimensions {
	pass := pointer.PassOp{}.Push(gtx.Ops)
	d := c.Layout(gtx, content)
	pass.Pop()
	return d
}

// IconButton is the 34dp round hover button used by the rail and headers.
type IconButton struct {
	Clickable widget.Clickable
	Icon      *theme.Icon
	// IconSize defaults to 18dp when zero.
	IconSize unit.Dp
	// Button diameter; defaults to 34dp when zero.
	Diameter unit.Dp
	// Disabled mutes the icon and ignores clicks.
	Disabled bool
}

// Layout paints the button. col is the idle icon colour.
func (b *IconButton) Layout(gtx layout.Context, pal theme.Palette, col color.NRGBA) layout.Dimensions {
	return layoutIconButton(gtx, &b.Clickable, b.Icon, b.IconSize, b.Diameter, b.Disabled, pal, col)
}

func layoutIconButton(gtx layout.Context, clk *widget.Clickable, icon *theme.Icon, isize, diam unit.Dp, disabled bool, pal theme.Palette, col color.NRGBA) layout.Dimensions {
	if diam == 0 {
		diam = 34
	}
	if isize == 0 {
		isize = 18
	}
	if disabled {
		col = theme.Alpha(col, 0x50)
	} else if clk.Hovered() {
		col = pal.Text
	}
	bg := color.NRGBA{}
	if clk.Hovered() && !disabled {
		bg = pal.Hover
	}
	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			fillCircle(gtx, image.Rect(0, 0, gtx.Dp(diam), gtx.Dp(diam)), bg)
			return layout.Dimensions{Size: image.Pt(gtx.Dp(diam), gtx.Dp(diam))}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Pt(gtx.Dp(diam), gtx.Dp(diam))
			return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return icon.Layout(gtx, isize, col)
				})
			})
		}),
	)
}

// WinButton is a 44x36 window control (minimize, maximize, close).
type WinButton struct {
	Clickable widget.Clickable
	Icon      *theme.Icon
	// Close paints the red hover background and a white glyph.
	Close bool
}

func (b *WinButton) Layout(gtx layout.Context, pal theme.Palette) layout.Dimensions {
	size := image.Pt(gtx.Dp(44), gtx.Dp(36))
	bg := color.NRGBA{}
	col := pal.Text
	if b.Clickable.Hovered() {
		if b.Close {
			bg = pal.CloseHover
			col = white
		} else {
			bg = pal.Hover
		}
	}
	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			fillRect(gtx, image.Rect(0, 0, size.X, size.Y), bg)
			return layout.Dimensions{Size: size}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(size)
			return b.Clickable.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return b.Icon.Layout(gtx, 12, col)
				})
			})
		}),
	)
}

// ButtonStyle selects a button look.
type ButtonStyle int

const (
	ButtonPrimary ButtonStyle = iota
	ButtonSecondary
	ButtonDanger
	ButtonChip
)

// Button is a text button with one of the modal button looks.
type Button struct {
	Clickable widget.Clickable
	Text      string
	Style     ButtonStyle
	// Disabled greys the button and ignores clicks.
	Disabled bool
}

func (b *Button) Layout(gtx layout.Context, pal theme.Palette, th *material.Theme) layout.Dimensions {
	bg, fg, size, radius := pal.Header, pal.Text, unit.Sp(13), unit.Dp(8)
	inset := layout.Inset{Top: 8, Bottom: 8, Left: 14, Right: 14}
	switch b.Style {
	case ButtonPrimary:
		bg, fg = pal.Accent, white
	case ButtonDanger:
		bg, fg = pal.Danger, white
	case ButtonChip:
		size, radius = unit.Sp(11), unit.Dp(8)
		inset = layout.Inset{Top: 4, Bottom: 4, Left: 8, Right: 8}
	}
	if b.Disabled {
		bg = theme.Mix(bg, pal.Panel, 0.5)
		fg = theme.Alpha(fg, 0x80)
	} else if b.Clickable.Hovered() && b.Style == ButtonPrimary {
		bg = pal.AccentDark
	}
	return b.Clickable.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Stack{Alignment: layout.Center}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
					fillRRect(gtx, r, radius, bg)
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, th, b.Text, size, fg, font.SemiBold, 1)
					})
				}),
			)
		})
	})
}

// Avatar is the initials circle; groups show the group icon on blue.
type Avatar struct {
	// Name is the peer name (initials source).
	Name string
	// Group shows the group glyph instead of initials.
	Group bool
	// Online colours the presence dot (DM only).
	Online bool
	// NoDot hides the presence dot (the chat header avatar).
	NoDot bool
	Size  unit.Dp
}

// Layout paints the avatar. The presence dot's ring is always panel-coloured,
// as the CSS box-shadow of .online-dot.
func (a Avatar) Layout(gtx layout.Context, pal theme.Palette, th *material.Theme) layout.Dimensions {
	size := a.Size
	if size == 0 {
		size = 38
	}
	px := gtx.Dp(size)
	r := image.Rect(0, 0, px, px)
	bg := pal.Accent
	if a.Group {
		bg = pal.Group
	}
	fillCircle(gtx, r, bg)
	cgtx := gtx
	cgtx.Constraints = layout.Exact(image.Pt(px, px))
	if a.Group {
		layout.Center.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
			return theme.IconGroup.Layout(gtx, 18, white)
		})
	} else {
		layout.Center.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, th, initials(a.Name), 14, white, font.Bold, 1)
		})
	}
	if !a.Group && !a.NoDot {
		// 10dp dot with a 2dp panel-coloured ring at the bottom-right corner.
		d, ring := gtx.Dp(10), gtx.Dp(2)
		cx, cy := px-ring-1, px-ring-1
		fillCircle(gtx, image.Rect(cx-d/2-ring, cy-d/2-ring, cx+d/2+ring, cy+d/2+ring), pal.Panel)
		dotCol := pal.TextMuted
		if a.Online {
			dotCol = pal.Online
		}
		fillCircle(gtx, image.Rect(cx-d/2, cy-d/2, cx+d/2, cy+d/2), dotCol)
	}
	return layout.Dimensions{Size: image.Pt(px, px)}
}

// initials mirrors the web UI's initials() helper.
func initials(name string) string {
	parts := strings.Fields(strings.TrimSpace(name))
	if len(parts) >= 2 {
		return strings.ToUpper(string([]rune(parts[0])[0]) + string([]rune(parts[1])[0]))
	}
	if name == "" {
		return "?"
	}
	r := []rune(name)
	if len(r) > 2 {
		r = r[:2]
	}
	return strings.ToUpper(string(r))
}

// FieldStyle selects the text field look.
type FieldStyle int

const (
	// FieldBoxed is the dialog input: Input background with a border.
	FieldBoxed FieldStyle = iota
	// FieldBare is the sidebar search: header background, no border.
	FieldBare
	// FieldComposer is the message input: Input background, no border.
	FieldComposer
)

// TextField is an editor with background, hint and padding.
type TextField struct {
	Editor widget.Editor
	// MultiLine allows line breaks; otherwise Enter submits.
	MultiLine bool
	// Style selects the look; the zero value is FieldBoxed.
	Style FieldStyle
}

// Layout draws the field with the given hint.
func (f *TextField) Layout(gtx layout.Context, pal theme.Palette, th *material.Theme, hint string) layout.Dimensions {
	f.Editor.SingleLine = !f.MultiLine
	f.Editor.Submit = false
	st := material.Editor(th, &f.Editor, hint)
	st.Color = pal.Text
	st.HintColor = pal.TextMuted
	st.SelectionColor = theme.Alpha(pal.Accent, 0x60)
	st.Font = theme.Font(font.Normal)
	bg, border, size := pal.Input, true, unit.Sp(13)
	inset := layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}
	switch f.Style {
	case FieldBare:
		bg, border = pal.Header, false
	case FieldComposer:
		border, size = false, unit.Sp(14)
		inset = layout.Inset{Top: 9, Bottom: 9, Left: 12, Right: 12}
	}
	st.TextSize = size
	minH := gtx.Constraints.Min.Y
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
			fillRRect(gtx, r, 8, bg)
			if border {
				strokeRRect(gtx, r, 8, 1, pal.Border)
			}
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			gtx.Constraints.Min.Y = minH
			return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					gtx.Constraints.Min.Y = 0
					return st.Layout(gtx)
				})
			})
		}),
	)
}

// Checkbox is a custom 16dp checkbox with the check glyph.
type Checkbox struct {
	Bool widget.Bool
	Text string
}

func (c *Checkbox) Layout(gtx layout.Context, pal theme.Palette, th *material.Theme) layout.Dimensions {
	return layoutCheckbox(gtx, &c.Bool, c.Text, pal, th)
}

func layoutCheckbox(gtx layout.Context, b *widget.Bool, text string, pal theme.Palette, th *material.Theme) layout.Dimensions {
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(16), gtx.Dp(16)))
				box := gtx.Constraints.Min.X
				r := image.Rect(0, 0, box, box)
				if b.Value {
					fillRRect(gtx, r, 4, pal.Accent)
					return layout.Inset{Left: 2, Top: 2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return theme.IconCheck.Layout(gtx, 12, white)
					})
				}
				fillRRect(gtx, r, 4, pal.Input)
				strokeRRect(gtx, r, 4, 1, pal.Border)
				return layout.Dimensions{Size: image.Pt(box, box)}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, th, text, 13, pal.Text, font.Normal, 1)
				})
			}),
		)
	})
}

// materialTheme keeps helper signatures short.
type materialTheme = material.Theme

// Menu is a floating text menu with one stable clickable per entry. Callers
// position it with op.Offset and paint it after the content it overlaps.
type Menu struct {
	open  bool
	items []*widget.Clickable
	// Width is the menu width; zero means 150dp.
	Width unit.Dp
}

func newMenu(n int) *Menu {
	m := &Menu{}
	for i := 0; i < n; i++ {
		m.items = append(m.items, new(widget.Clickable))
	}
	return m
}

// menuRowHeight is the height of one menu entry.
func menuRowHeight(gtx layout.Context) int { return gtx.Dp(34) }

// height returns the pixel height of the menu (rows plus padding).
func (m *Menu) height(gtx layout.Context, _ *UI) int {
	return menuRowHeight(gtx)*len(m.items) + gtx.Dp(8)
}

// layout draws the menu at the current origin and returns the index of the
// entry that was clicked this frame, or -1.
func (m *Menu) layout(gtx layout.Context, u *UI, entries []string, danger int) int {
	w := m.Width
	if w == 0 {
		w = 150
	}
	rowH := menuRowHeight(gtx)
	h := rowH*len(entries) + gtx.Dp(8)
	fillRRect(gtx, image.Rect(0, 0, gtx.Dp(w), h), 8, u.pal.Panel)
	strokeRRect(gtx, image.Rect(0, 0, gtx.Dp(w), h), 8, 1, u.pal.Border)
	// Absorb clicks inside menu padding/background so they don't fall through.
	menuArea := clip.Rect(image.Rect(0, 0, gtx.Dp(w), h)).Push(gtx.Ops)
	event.Op(gtx.Ops, m)
	menuArea.Pop()
	picked := -1
	for i, txt := range entries {
		if i >= len(m.items) {
			break
		}
		c := m.items[i]
		bg := color.NRGBA{}
		if c.Hovered() {
			bg = u.pal.Hover
		}
		if c.Clicked(gtx) {
			picked = i
		}
		off := op.Offset(image.Pt(gtx.Dp(4), gtx.Dp(4)+rowH*i)).Push(gtx.Ops)
		c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(w)-gtx.Dp(8), rowH))
			r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
			fillRRect(gtx, r, 6, bg)
			return layout.Inset{Left: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					col := u.pal.Text
					if i == danger {
						col = u.pal.Danger
					}
					return label(gtx, u.th, txt, 13, col, font.Normal, 1)
				})
			})
		})
		off.Pop()
	}
	return picked
}
