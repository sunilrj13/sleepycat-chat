// Package theme holds the PingBox color palette (light and dark, matching the
// previous web UI), the Gio material theme built from it, and the app's
// stroke/fill icons.
package theme

import (
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/text"
	"gioui.org/widget/material"
)

// Palette mirrors the CSS custom properties of the previous web interface.
type Palette struct {
	Dark bool

	App    color.NRGBA // backdrop behind the panels
	Panel  color.NRGBA // sidebar, dialogs, hover action bar
	Header color.NRGBA // title bar, chat header, composer strip
	Chat   color.NRGBA // conversation wallpaper
	Hover  color.NRGBA
	Active color.NRGBA // selected row, active filter pill

	BubbleIn  color.NRGBA
	BubbleOut color.NRGBA
	Input     color.NRGBA
	Border    color.NRGBA

	Text      color.NRGBA
	TextMuted color.NRGBA

	Accent     color.NRGBA // teal
	AccentDark color.NRGBA // teal-dark (group sender names)
	Tick       color.NRGBA // read-receipt blue
	Danger     color.NRGBA
	Warn       color.NRGBA // executable file badge
	Group      color.NRGBA // group avatar
	Online     color.NRGBA // presence dot
	Link       color.NRGBA
	CloseHover color.NRGBA // window close button hover
}

// Dark is the dark palette (#0b141a wallpaper).
func Dark() Palette {
	return Palette{
		Dark:       true,
		App:        hex(0x0b141a),
		Panel:      hex(0x111b21),
		Header:     hex(0x202c33),
		Chat:       hex(0x0b141a),
		Hover:      hex(0x202c33),
		Active:     hex(0x2a3942),
		BubbleIn:   hex(0x202c33),
		BubbleOut:  hex(0x005c4b),
		Input:      hex(0x2a3942),
		Border:     hex(0x2a3942),
		Text:       hex(0xe9edef),
		TextMuted:  hex(0x8696a0),
		Accent:     hex(0x00a884),
		AccentDark: hex(0x008069),
		Tick:       hex(0x53bdeb),
		Danger:     hex(0xef4444),
		Warn:       hex(0xf59e0b),
		Group:      hex(0x3b82f6),
		Online:     hex(0x25d366),
		Link:       hex(0x027eb5),
		CloseHover: hex(0xe81123),
	}
}

// Light is the light palette (clean cool surfaces with crisp contrast).
func Light() Palette {
	return Palette{
		Dark:       false,
		App:        hex(0xf4f6f9),
		Panel:      hex(0xffffff),
		Header:     hex(0xf8fafc),
		Chat:       hex(0xeef2f6),
		Hover:      hex(0xeff4f8),
		Active:     hex(0xdff5ee),
		BubbleIn:   hex(0xffffff),
		BubbleOut:  hex(0xc9f7dc),
		Input:      hex(0xffffff),
		Border:     hex(0xd8e1ea),
		Text:       hex(0x0f172a),
		TextMuted:  hex(0x526375),
		Accent:     hex(0x00a884),
		AccentDark: hex(0x008069),
		Tick:       hex(0x0ea5e9),
		Danger:     hex(0xef4444),
		Warn:       hex(0xf59e0b),
		Group:      hex(0x3b82f6),
		Online:     hex(0x22c55e),
		Link:       hex(0x0284c7),
		CloseHover: hex(0xe81123),
	}
}

// ForMode resolves the user's theme setting ("light", "dark" or "system").
func ForMode(mode string, osDark bool) Palette {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "dark":
		return Dark()
	case "light":
		return Light()
	default:
		if osDark {
			return Dark()
		}
		return Light()
	}
}

func hex(c uint32) color.NRGBA {
	return color.NRGBA{A: 0xff, R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c)}
}

// Alpha returns c with a different alpha channel.
func Alpha(c color.NRGBA, a uint8) color.NRGBA {
	c.A = a
	return c
}

// Mix blends a and b; t=0 gives a, t=1 gives b. It stands in for the CSS
// color-mix() used for quote and code-card backgrounds.
func Mix(a, b color.NRGBA, t float32) color.NRGBA {
	// Blend in straight alpha, weighting each color by its own alpha.
	ia, ib := float32(a.A)/255, float32(b.A)/255
	wa, wb := ia*(1-t), ib*t
	outA := wa + wb
	if outA == 0 {
		return color.NRGBA{}
	}
	mix := func(x, y uint8) uint8 {
		return uint8((float32(x)*wa + float32(y)*wb) / outA)
	}
	return color.NRGBA{
		R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B),
		A: uint8(outA*255 + 0.5),
	}
}

// Font families: the native UI font of each platform first, then the embedded
// Go fonts so text renders even where a system font scan finds nothing.
const (
	UIFace   = "Segoe UI, SF Pro Text, Helvetica Neue, Ubuntu, Noto Sans, DejaVu Sans, Go"
	MonoFace = "Cascadia Mono, Consolas, SF Mono, Menlo, DejaVu Sans Mono, Go Mono"
)

// NewTheme builds a material theme on p. The shaper loads the system fonts
// and keeps the Go font collection as a guaranteed fallback.
func NewTheme(p Palette) *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	th.Face = UIFace
	th.TextSize = 14
	fg, bg := p.Text, p.Panel
	th.Palette = material.Palette{
		Fg:         fg,
		Bg:         bg,
		ContrastBg: p.Accent,
		ContrastFg: color.NRGBA{A: 0xff, R: 0xff, G: 0xff, B: 0xff},
	}
	return th
}

// Font returns the font for body text in the given weight.
func Font(weight font.Weight) font.Font {
	return font.Font{Typeface: UIFace, Weight: weight}
}

// MonoFont returns the monospace font used for code cards.
func MonoFont() font.Font {
	return font.Font{Typeface: MonoFace}
}
