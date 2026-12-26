package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/bmp"  // decode bmp previews
	_ "golang.org/x/image/webp" // decode webp previews
	_ "image/jpeg"
	_ "image/png"
)

// Attachment kinds staged in the composer.
const (
	AttachPath  = "path"  // file or folder on disk, sent with SendFiles
	AttachBytes = "bytes" // in-memory PNG, sent with SendBytesAsFile
)

// PendingAttachment is a file or pasted image waiting to be sent.
type PendingAttachment struct {
	Kind     string
	FileName string
	Path     string
	SizeText string
	PNGBytes []byte
	Thumb    image.Image
	// ThumbOp is the GPU texture of Thumb (built when staged).
	ThumbOp paint.ImageOp
}

// maxPreviewBytes caps the files the cache decodes (20 MB, as in the plan).
const (
	maxPreviewBytes  = 20 << 20
	maxPreviewPixels = 20_000_000 // Bound decoded memory, not just compressed file size.
	maxGIFFrames     = 120
	maxGIFDim        = 480
)

// gifFrame is one composited animation frame of an animated GIF.
type gifFrame struct {
	Op    paint.ImageOp
	Delay time.Duration
}

// decodedImage is the result of decoding a preview off the UI thread.
type decodedImage struct {
	Key        string
	Thumb      image.Image
	Full       image.Image
	GIFFrames  []gifFrame
	GIFTotalMs int64
	GIFSize    image.Point
}

// MediaCache is a least-recently-used cache of decoded image previews, keyed
// by transfer id or local path. Decoding happens in a goroutine; the frame
// that requested a missing entry is invalidated when the decode completes.
type MediaCache struct {
	max  int
	mu   sync.Mutex
	keys []string
	imgs map[string]decodedImage
	ops  map[string]paint.ImageOp
	// pending decodes, so the same file is only decoded once
	loading    map[string]bool
	generation uint64
}

// NewMediaCache returns a cache holding up to max previews.
func NewMediaCache(max int) MediaCache {
	if max < 1 {
		max = 1
	}
	return MediaCache{max: max, imgs: map[string]decodedImage{}, ops: map[string]paint.ImageOp{}, loading: map[string]bool{}}
}

// Len returns the number of cached previews.
func (m *MediaCache) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.keys)
}

// Get returns the cached texture for a key, if decoded already.
func (m *MediaCache) Get(key string) (paint.ImageOp, image.Point, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.imgs[key]; !ok {
		return paint.ImageOp{}, image.Point{}, false
	}
	m.touch(key)
	op, ok := m.ops[key]
	if !ok {
		op = paint.NewImageOp(toRGBA(m.imgs[key].Thumb))
		m.ops[key] = op
	}
	return op, m.imgs[key].Thumb.Bounds().Size(), true
}

// touch moves key to the most-recent position.
func (m *MediaCache) touch(key string) {
	for i, k := range m.keys {
		if k == key {
			m.keys = append(m.keys[:i], m.keys[i+1:]...)
			m.keys = append(m.keys, key)
			return
		}
	}
	m.keys = append(m.keys, key)
}

// Full returns the full-size decoded image for the lightbox.
func (m *MediaCache) Full(key string) (image.Image, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	img, ok := m.imgs[key]
	return img.Full, ok
}

// GIF returns the animated frames, total loop duration (ms), and dimensions for key if it is an animated GIF.
func (m *MediaCache) GIF(key string) ([]gifFrame, int64, image.Point, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	img, ok := m.imgs[key]
	if !ok || len(img.GIFFrames) <= 1 || img.GIFTotalMs <= 0 {
		return nil, 0, image.Point{}, false
	}
	m.touch(key)
	return img.GIFFrames, img.GIFTotalMs, img.GIFSize, true
}

// activeGIFFrame selects the frame to show at now and returns the duration until the next frame.
func activeGIFFrame(frames []gifFrame, totalMs int64, now time.Time) (paint.ImageOp, time.Duration) {
	if len(frames) == 0 {
		return paint.ImageOp{}, 0
	}
	if len(frames) == 1 || totalMs <= 0 {
		return frames[0].Op, 0
	}
	posMs := now.UnixMilli() % totalMs
	if posMs < 0 {
		posMs += totalMs
	}
	var acc int64
	for _, fr := range frames {
		dMs := fr.Delay.Milliseconds()
		if dMs < 20 {
			dMs = 100
		}
		if posMs < acc+dMs {
			rem := time.Duration(acc+dMs-posMs) * time.Millisecond
			return fr.Op, rem
		}
		acc += dMs
	}
	return frames[0].Op, 100 * time.Millisecond
}

func activeFrameNext(gtx layout.Context, frames []gifFrame, totalMs int64, dst *paint.ImageOp) time.Duration {
	frameOp, rem := activeGIFFrame(frames, totalMs, gtx.Now)
	*dst = frameOp
	if rem > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(rem)})
	}
	return rem
}

// Request decodes path in the background unless it is cached or already
// loading. done is called with the result from another goroutine.
func (m *MediaCache) Request(key, path string, done func(decodedImage)) bool {
	m.mu.Lock()
	if _, ok := m.imgs[key]; ok {
		m.mu.Unlock()
		return false
	}
	if m.loading[key] {
		m.mu.Unlock()
		return false
	}
	m.loading[key] = true
	generation := m.generation
	m.mu.Unlock()
	go func() {
		img := decodePreview(path)
		m.mu.Lock()
		if generation != m.generation {
			m.mu.Unlock()
			return // cache was cleared while this decode was running
		}
		delete(m.loading, key)
		m.mu.Unlock()
		if img.Thumb == nil {
			return
		}
		done(decodedImage{
			Key:        key,
			Thumb:      img.Thumb,
			Full:       img.Full,
			GIFFrames:  img.GIFFrames,
			GIFTotalMs: img.GIFTotalMs,
			GIFSize:    img.GIFSize,
		})
	}()
	return true
}

// Put stores a decoded preview, evicting the least recently used entry.
func (m *MediaCache) Put(d decodedImage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.imgs[d.Key]; ok {
		m.touch(d.Key)
		return
	}
	for len(m.keys) >= m.max {
		old := m.keys[0]
		m.keys = m.keys[1:]
		delete(m.imgs, old)
		delete(m.ops, old)
	}
	m.imgs[d.Key] = d
	m.keys = append(m.keys, d.Key)
}

// Clear drops every cached texture (called when the window is hidden).
func (m *MediaCache) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys = nil
	m.imgs = map[string]decodedImage{}
	m.ops = map[string]paint.ImageOp{}
	m.loading = map[string]bool{}
	m.generation++
}

// decodePreview loads an image file and builds a bubble thumbnail (max
// 240x180) and a lightbox copy capped at 1600 px.
func decodePreview(path string) decodedImage {
	f, err := os.Open(path)
	if err != nil {
		return decodedImage{}
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > maxPreviewBytes {
		return decodedImage{}
	}
	if strings.HasSuffix(strings.ToLower(path), ".gif") {
		if d := decodeAnimatedGIF(f); d.Thumb != nil {
			return d
		}
		if _, err := f.Seek(0, 0); err != nil {
			return decodedImage{}
		}
	}
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxPreviewPixels {
		return decodedImage{}
	}
	if _, err := f.Seek(0, 0); err != nil {
		return decodedImage{}
	}
	src, _, err := image.Decode(f)
	if err != nil {
		return decodedImage{}
	}
	full := src
	if b := src.Bounds(); b.Dx() > 1600 || b.Dy() > 1600 {
		full = scaleTo(src, 1600, 1600)
	}
	return decodedImage{Thumb: scaleTo(src, 320, 240), Full: full}
}

// decodeAnimatedGIF composites frames of an animated GIF (respecting disposal methods).
func decodeAnimatedGIF(f *os.File) decodedImage {
	g, err := gif.DecodeAll(f)
	if err != nil || len(g.Image) == 0 {
		return decodedImage{}
	}
	cw, ch := g.Config.Width, g.Config.Height
	if cw <= 0 || ch <= 0 || int64(cw)*int64(ch) > maxPreviewPixels {
		return decodedImage{}
	}
	canvas := image.NewRGBA(image.Rect(0, 0, cw, ch))
	var prev *image.RGBA
	count := len(g.Image)
	if count > maxGIFFrames {
		count = maxGIFFrames
	}
	frames := make([]gifFrame, 0, count)
	var totalMs int64
	var firstFull image.Image
	for i := 0; i < count; i++ {
		src := g.Image[i]
		disposal := byte(gif.DisposalNone)
		if i < len(g.Disposal) {
			disposal = g.Disposal[i]
		}
		if disposal == gif.DisposalPrevious {
			prev = image.NewRGBA(canvas.Bounds())
			copy(prev.Pix, canvas.Pix)
		}
		draw.Draw(canvas, src.Bounds(), src, src.Bounds().Min, draw.Over)

		snap := image.NewRGBA(canvas.Bounds())
		copy(snap.Pix, canvas.Pix)
		if i == 0 {
			firstFull = snap
		}
		scaled := scaleTo(snap, maxGIFDim, maxGIFDim)
		delayMs := int64(100)
		if i < len(g.Delay) && g.Delay[i] > 0 {
			delayMs = int64(g.Delay[i]) * 10
		}
		if delayMs < 20 {
			delayMs = 100
		}
		frames = append(frames, gifFrame{
			Op:    paint.NewImageOp(toRGBA(scaled)),
			Delay: time.Duration(delayMs) * time.Millisecond,
		})
		totalMs += delayMs

		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, src.Bounds(), image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			if prev != nil {
				copy(canvas.Pix, prev.Pix)
			}
		}
	}
	thumb := scaleTo(firstFull, 240, 180)
	full := firstFull
	if b := firstFull.Bounds(); b.Dx() > 1600 || b.Dy() > 1600 {
		full = scaleTo(firstFull, 1600, 1600)
	}
	if len(frames) == 1 {
		return decodedImage{Thumb: thumb, Full: full}
	}
	gifSz := scaleTo(firstFull, maxGIFDim, maxGIFDim).Bounds().Size()
	return decodedImage{
		Thumb:      thumb,
		Full:       full,
		GIFFrames:  frames,
		GIFTotalMs: totalMs,
		GIFSize:    gifSz,
	}
}

// scaleTo returns img scaled down to fit maxW x maxH, keeping its aspect.
// Images that already fit are returned unchanged.
func scaleTo(img image.Image, maxW, maxH int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || (w <= maxW && h <= maxH) {
		return img
	}
	s := float32(maxW) / float32(w)
	if float32(h)*s > float32(maxH) {
		s = float32(maxH) / float32(h)
	}
	nw, nh := int(float32(w)*s+0.5), int(float32(h)*s+0.5)
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, xdraw.Src, nil)
	return dst
}

// toRGBA converts an image to premultiplied RGBA (Gio's upload format).
func toRGBA(src image.Image) *image.RGBA {
	if r, ok := src.(*image.RGBA); ok {
		return r
	}
	dst := image.NewRGBA(image.Rect(0, 0, src.Bounds().Dx(), src.Bounds().Dy()))
	draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Src)
	return dst
}

// decodePNG decodes pasted PNG bytes for the pending thumbnail.
func decodePNG(data []byte) image.Image {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return scaleTo(img, 88, 88)
}

// isImageFile mirrors the web UI's isImageFile helper.
func isImageFile(name string) bool {
	n := strings.ToLower(name)
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp"} {
		if strings.HasSuffix(n, ext) {
			return true
		}
	}
	return false
}

// formatBytes mirrors the web UI's formatBytes helper.
func formatBytes(n int64) string {
	if n == 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB"}
	val := float64(n)
	i := 0
	for val >= 1024 && i < len(units)-1 {
		val /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d %s", n, units[i])
	}
	if val >= 100 {
		return fmt.Sprintf("%.0f %s", val, units[i])
	}
	if val >= 10 {
		return fmt.Sprintf("%.1f %s", val, units[i])
	}
	return fmt.Sprintf("%.2f %s", val, units[i])
}

// baseName is the last path element for either separator.
func baseName(p string) string {
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		return p[i+1:]
	}
	return filepath.Base(p)
}

// readAllCap reads up to maxPreviewBytes from r.
func readAllCap(r io.Reader) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, maxPreviewBytes+1))
}

// paintImageFit draws img scaled down to fit a max x max box, centred in the
// box's top-left (returns the drawn size).
func paintImageFit(gtx layout.Context, img paint.ImageOp, limit unit.Dp) layout.Dimensions {
	m := gtx.Dp(limit)
	sz := img.Size()
	w, h := sz.X, sz.Y
	if w == 0 || h == 0 {
		return layout.Dimensions{Size: image.Pt(m, m)}
	}
	if w > m || h > m {
		s := float32(m) / float32(max(w, h))
		w, h = int(float32(w)*s+0.5), int(float32(h)*s+0.5)
	}
	paintSprite(gtx, img, image.Rect(0, 0, w, h))
	return layout.Dimensions{Size: image.Pt(w, h)}
}
