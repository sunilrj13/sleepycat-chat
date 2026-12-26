package theme

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"strings"
	"sync"

	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
)

// Icon is a stroke/fill icon taken verbatim from the previous web UI's SVG
// markup, rasterized on demand for each color and pixel size and cached.
type Icon struct {
	svg string

	mu    sync.Mutex
	cache map[iconKey]paint.ImageOp
}

type iconKey struct {
	col  color.NRGBA
	size int
}

const strokeAttrs = `fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"`
const winAttrs = `fill="none" stroke="currentColor" stroke-width="1.5"`

// NewIcon wraps an SVG body. The body is drawn in a viewBox of the given size.
func NewIcon(viewBox int, attrs, body string) *Icon {
	return &Icon{
		svg: fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" %s>%s</svg>`, viewBox, viewBox, attrs, body),
	}
}

// The icons used by the window chrome (16 unit grid, 1.5 stroke).
var (
	IconMinimize = NewIcon(16, winAttrs, `<path d="M3 8h10"/>`)
	IconMaximize = NewIcon(16, winAttrs, `<rect x="3" y="3" width="10" height="10" rx="1"/>`)
	IconClose    = NewIcon(16, winAttrs, `<path d="M3.5 3.5l9 9M12.5 3.5l-9 9"/>`)
	IconX        = NewIcon(16, strokeAttrs, `<path d="M4 4l8 8M12 4l-8 8"/>`)
)

// The 24 unit stroke icons shared by the rail, chat header and message
// action bar.
var (
	IconGroup      = NewIcon(24, strokeAttrs, `<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/>`)
	IconBroadcast  = NewIcon(24, strokeAttrs, `<path d="M3 11l18-5v12L3 14v-3z"/><path d="M11.6 16.8a3 3 0 1 1-5.8-1.6"/>`)
	IconAddPeer    = NewIcon(24, strokeAttrs, `<path d="M16 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2"/><circle cx="8.5" cy="7" r="4"/><line x1="20" y1="8" x2="20" y2="14"/><line x1="23" y1="11" x2="17" y2="11"/>`)
	IconSearch     = NewIcon(24, strokeAttrs, `<circle cx="11" cy="11" r="8"/><line x1="21" y1="21" x2="16.65" y2="16.65"/>`)
	IconSettings   = NewIcon(24, strokeAttrs, `<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/>`)
	IconPin        = NewIcon(24, strokeAttrs, `<path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/>`)
	IconVolume     = NewIcon(24, strokeAttrs, `<path d="M11 5L6 9H2v6h4l5 4V5z"/><path d="M15.54 8.46a5 5 0 0 1 0 7.07"/>`)
	IconMute       = NewIcon(24, strokeAttrs, `<path d="M11 5L6 9H2v6h4l5 4V5z"/><line x1="23" y1="9" x2="17" y2="15"/><line x1="17" y1="9" x2="23" y2="15"/>`)
	IconFolder     = NewIcon(24, strokeAttrs, `<path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/>`)
	IconFolderPlus = NewIcon(24, strokeAttrs, `<path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/><line x1="12" y1="11" x2="12" y2="17"/><line x1="9" y1="14" x2="15" y2="14"/>`)
	IconMore       = NewIcon(24, strokeAttrs, `<circle cx="12" cy="5" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="12" cy="19" r="1"/>`)
	IconSmile      = NewIcon(24, strokeAttrs, `<circle cx="12" cy="12" r="10"/><path d="M8 14s1.5 2 4 2 4-2 4-2"/><line x1="9" y1="9" x2="9.01" y2="9"/><line x1="15" y1="9" x2="15.01" y2="9"/>`)
	IconPaperclip  = NewIcon(24, strokeAttrs, `<path d="M21.44 11.05l-9.19 9.19a6 6 0 0 1-8.49-8.49l9.19-9.19a4 4 0 0 1 5.66 5.66l-9.2 9.19a2 2 0 0 1-2.83-2.83l8.49-8.48"/>`)
	IconFile       = NewIcon(24, strokeAttrs, `<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/>`)
	IconClock      = NewIcon(24, strokeAttrs, `<circle cx="12" cy="12" r="9"/><polyline points="12 7 12 12 15 14"/>`)
	IconCopy       = NewIcon(24, strokeAttrs, `<rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>`)
	IconReply      = NewIcon(24, strokeAttrs, `<polyline points="9 17 4 12 9 7"/><path d="M20 18v-2a4 4 0 0 0-4-4H4"/>`)
	IconForward    = NewIcon(24, strokeAttrs, `<polyline points="15 17 20 12 15 7"/><path d="M4 18v-2a4 4 0 0 1 4-4h12"/>`)
	IconTrash        = NewIcon(24, strokeAttrs, `<polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/>`)
	IconCheck        = NewIcon(24, strokeAttrs, `<polyline points="20 6 9 17 4 12"/>`)
	IconEdit         = NewIcon(24, strokeAttrs, `<path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/><path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z"/>`)
	IconArrowDown    = NewIcon(24, strokeAttrs, `<line x1="12" y1="5" x2="12" y2="19"/><polyline points="19 12 12 19 5 12"/>`)
	IconChevronLeft  = NewIcon(24, strokeAttrs, `<polyline points="15 18 9 12 15 6"/>`)
	IconChevronRight = NewIcon(24, strokeAttrs, `<polyline points="9 18 15 12 9 6"/>`)
)

// IconSend is the filled paper plane of the send button.
var IconSend = NewIcon(24, `fill="currentColor" stroke="none"`, `<path d="M2.01 21L23 12 2.01 3 2 10l15 2-15 2z"/>`)

// Image rasterizes the icon at size square pixels in col. Results are
// cached; the returned op must not be mutated.
func (ic *Icon) Image(size int, col color.NRGBA) paint.ImageOp {
	if size < 1 {
		size = 1
	}
	key := iconKey{col: col, size: size}
	ic.mu.Lock()
	defer ic.mu.Unlock()
	if op, ok := ic.cache[key]; ok {
		return op
	}
	if ic.cache == nil {
		ic.cache = make(map[iconKey]paint.ImageOp)
	}
	img := renderSVG(ic.svg, size, col)
	op := paint.NewImageOp(img)
	ic.cache[key] = op
	return op
}

// Layout draws the icon at size dp in col and reports its dimensions.
func (ic *Icon) Layout(gtx layout.Context, size unit.Dp, col color.NRGBA) layout.Dimensions {
	px := gtx.Dp(size)
	op := ic.Image(px, col)
	op.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(px, px)}
}

// LayoutPx is Layout for a size already expressed in pixels.
func (ic *Icon) LayoutPx(gtx layout.Context, px int, col color.NRGBA) layout.Dimensions {
	op := ic.Image(px, col)
	op.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(px, px)}
}

// renderSVG draws an SVG document into a new premultiplied RGBA image.
func renderSVG(svg string, size int, col color.NRGBA) *image.RGBA {
	css := fmt.Sprintf("#%02x%02x%02x", col.R, col.G, col.B)
	doc := strings.ReplaceAll(svg, "currentColor", css)
	icon, err := oksvg.ReadIconStream(bytes.NewReader([]byte(doc)))
	if err != nil {
		// The icon set is embedded and tested, so a parse failure is a bug.
		panic("theme: bad icon svg: " + err.Error())
	}
	icon.SetTarget(0, 0, float64(size), float64(size))
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	scanner := rasterx.NewScannerGV(size, size, img, img.Bounds())
	icon.Draw(rasterx.NewDasher(size, size, scanner), float64(col.A)/255)
	return img
}
