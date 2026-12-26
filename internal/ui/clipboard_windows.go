//go:build windows

package ui

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/image/bmp"
	"golang.org/x/sys/windows"
)

var (
	user32Clip   = windows.NewLazySystemDLL("user32.dll")
	kernel32Clip = windows.NewLazySystemDLL("kernel32.dll")
	shell32Clip  = windows.NewLazySystemDLL("shell32.dll")

	procOpenClipboard              = user32Clip.NewProc("OpenClipboard")
	procCloseClipboard             = user32Clip.NewProc("CloseClipboard")
	procIsClipboardFormatAvailable = user32Clip.NewProc("IsClipboardFormatAvailable")
	procGetClipboardData           = user32Clip.NewProc("GetClipboardData")
	procRegisterClipboardFormatW   = user32Clip.NewProc("RegisterClipboardFormatW")

	procGlobalLock    = kernel32Clip.NewProc("GlobalLock")
	procGlobalUnlock  = kernel32Clip.NewProc("GlobalUnlock")
	procGlobalSize    = kernel32Clip.NewProc("GlobalSize")
	procRtlMoveMemory = kernel32Clip.NewProc("RtlMoveMemory")

	procDragQueryFileW = shell32Clip.NewProc("DragQueryFileW")
)

const (
	cfDIB         = 8
	cfUnicodeText = 13
	cfHDrop       = 15
	cfDIBV5       = 17

	biRGB       = 0
	biBitfields = 3
)

type clipContent struct {
	kind     string // "image", "files", "text"
	pngBytes []byte
	paths    []string
	text     string
}

func openClipboardWithRetry(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		r, _, _ := procOpenClipboard.Call(0)
		if r != 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("clipboard busy")
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func formatAvailable(fmtID uintptr) bool {
	if fmtID == 0 {
		return false
	}
	r, _, _ := procIsClipboardFormatAvailable.Call(fmtID)
	return r != 0
}

func registerPNGFormat() uintptr {
	p, err := windows.UTF16PtrFromString("PNG")
	if err != nil {
		return 0
	}
	r, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(p)))
	return r
}

func copyClipboardHandleBytes(fmtID uintptr) ([]byte, bool) {
	hMem, _, _ := procGetClipboardData.Call(fmtID)
	if hMem == 0 {
		return nil, false
	}
	sz, _, _ := procGlobalSize.Call(hMem)
	if sz == 0 {
		return nil, false
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return nil, false
	}
	defer procGlobalUnlock.Call(hMem)
	buf := make([]byte, int(sz))
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), ptr, sz)
	return buf, true
}

// readClipboardContent reads image, copied files, or text from the Windows clipboard.
func readClipboardContent() (clipContent, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	pngFmt := registerPNGFormat()
	hasPNG := formatAvailable(pngFmt)
	hasDIBV5 := formatAvailable(cfDIBV5)
	hasDIB := formatAvailable(cfDIB)
	hasFiles := formatAvailable(cfHDrop)
	hasText := formatAvailable(cfUnicodeText)

	if !hasPNG && !hasDIBV5 && !hasDIB && !hasFiles && !hasText {
		return clipContent{}, nil
	}
	if err := openClipboardWithRetry(350 * time.Millisecond); err != nil {
		return clipContent{}, err
	}

	var rawPNG, rawDIBV5, rawDIB []byte
	var paths []string
	var text string

	if hasPNG {
		rawPNG, _ = copyClipboardHandleBytes(pngFmt)
	}
	if len(rawPNG) == 0 && hasDIBV5 {
		rawDIBV5, _ = copyClipboardHandleBytes(cfDIBV5)
	}
	if len(rawPNG) == 0 && len(rawDIBV5) == 0 && hasDIB {
		rawDIB, _ = copyClipboardHandleBytes(cfDIB)
	}
	if len(rawPNG) == 0 && len(rawDIBV5) == 0 && len(rawDIB) == 0 {
		if hasFiles {
			if hDrop, _, _ := procGetClipboardData.Call(cfHDrop); hDrop != 0 {
				paths = queryDropFiles(hDrop)
			}
		}
		if len(paths) == 0 && hasText {
			if rawText, ok := copyClipboardHandleBytes(cfUnicodeText); ok && len(rawText) >= 2 {
				u16 := make([]uint16, len(rawText)/2)
				for i := range u16 {
					u16[i] = binary.LittleEndian.Uint16(rawText[i*2:])
				}
				text = windows.UTF16ToString(u16)
			}
		}
	}
	procCloseClipboard.Call()

	if len(rawPNG) > 8 && bytes.HasPrefix(rawPNG, []byte{0x89, 'P', 'N', 'G'}) {
		return clipContent{kind: "image", pngBytes: rawPNG}, nil
	}
	if len(rawDIBV5) > 0 {
		if out, err := decodeDIBToPNG(rawDIBV5); err == nil {
			return clipContent{kind: "image", pngBytes: out}, nil
		}
	}
	if len(rawDIB) > 0 {
		if out, err := decodeDIBToPNG(rawDIB); err == nil {
			return clipContent{kind: "image", pngBytes: out}, nil
		}
	}
	if len(paths) > 0 {
		return clipContent{kind: "files", paths: paths}, nil
	}
	if text != "" {
		return clipContent{kind: "text", text: text}, nil
	}
	return clipContent{}, nil
}

func queryDropFiles(hDrop uintptr) []string {
	count, _, _ := procDragQueryFileW.Call(hDrop, 0xFFFFFFFF, 0, 0)
	if count == 0 {
		return nil
	}
	paths := make([]string, 0, int(count))
	for i := uintptr(0); i < count; i++ {
		n, _, _ := procDragQueryFileW.Call(hDrop, i, 0, 0)
		if n == 0 {
			continue
		}
		buf := make([]uint16, n+1)
		procDragQueryFileW.Call(hDrop, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if p := syscall.UTF16ToString(buf); p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// decodeDIBToPNG converts Windows CF_DIB / CF_DIBV5 clipboard bytes into PNG.
func decodeDIBToPNG(dib []byte) ([]byte, error) {
	if len(dib) < 40 {
		return nil, errors.New("dib header too short")
	}
	biSize := int(binary.LittleEndian.Uint32(dib[0:4]))
	if biSize < 40 || biSize > len(dib) {
		return nil, errors.New("invalid dib header size")
	}
	w := int(int32(binary.LittleEndian.Uint32(dib[4:8])))
	rawH := int(int32(binary.LittleEndian.Uint32(dib[8:12])))
	topDown := rawH < 0
	h := rawH
	if h < 0 {
		h = -h
	}
	if w <= 0 || h <= 0 || w > 16384 || h > 16384 {
		return nil, errors.New("invalid dib dimensions")
	}
	bpp := int(binary.LittleEndian.Uint16(dib[14:16]))
	compression := binary.LittleEndian.Uint32(dib[16:20])
	clrUsed := int(binary.LittleEndian.Uint32(dib[32:36]))

	pixelOff := biSize
	if biSize == 40 && compression == biBitfields {
		pixelOff += 12
	}
	if bpp <= 8 {
		nColors := clrUsed
		if nColors == 0 {
			nColors = 1 << bpp
		}
		pixelOff += nColors * 4
	}
	if pixelOff > len(dib) {
		return nil, errors.New("dib pixel data truncated")
	}

	if bpp == 32 && (compression == biRGB || compression == biBitfields) {
		return decode32BitDIB(dib, w, h, topDown, biSize, compression, pixelOff)
	}

	// Fallback for 24bpp, 16bpp, 8bpp etc. via standard BMP decoder.
	var bmpBuf bytes.Buffer
	fileSize := uint32(14 + len(dib))
	bmpBuf.Write([]byte{'B', 'M'})
	_ = binary.Write(&bmpBuf, binary.LittleEndian, fileSize)
	_ = binary.Write(&bmpBuf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&bmpBuf, binary.LittleEndian, uint32(14+pixelOff))
	bmpBuf.Write(dib)

	img, err := bmp.Decode(&bmpBuf)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func decode32BitDIB(dib []byte, w, h int, topDown bool, biSize int, compression uint32, pixelOff int) ([]byte, error) {
	need := w * h * 4
	if pixelOff+need > len(dib) {
		return nil, errors.New("32-bit dib pixel data truncated")
	}
	var rMask, gMask, bMask, aMask uint32 = 0x00FF0000, 0x0000FF00, 0x000000FF, 0xFF000000
	if compression == biBitfields {
		if len(dib) >= 52 {
			rMask = binary.LittleEndian.Uint32(dib[40:44])
			gMask = binary.LittleEndian.Uint32(dib[44:48])
			bMask = binary.LittleEndian.Uint32(dib[48:52])
		}
		if biSize >= 56 && len(dib) >= 56 {
			aMask = binary.LittleEndian.Uint32(dib[52:56])
		} else {
			aMask = 0
		}
	} else if biSize == 40 {
		// Standard 32-bit BI_RGB BITMAPINFOHEADER stores BGRX (unused alpha byte).
		aMask = 0
	}

	rShift, rScale := maskShiftScale(rMask)
	gShift, gScale := maskShiftScale(gMask)
	bShift, bScale := maskShiftScale(bMask)
	aShift, aScale := maskShiftScale(aMask)

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	allAlphaZero := aMask != 0
	pixels := dib[pixelOff:]
	for y := 0; y < h; y++ {
		dstY := y
		if !topDown {
			dstY = h - 1 - y
		}
		rowOff := y * w * 4
		for x := 0; x < w; x++ {
			v := binary.LittleEndian.Uint32(pixels[rowOff+x*4:])
			r := extractChannel(v, rMask, rShift, rScale)
			g := extractChannel(v, gMask, gShift, gScale)
			b := extractChannel(v, bMask, bShift, bScale)
			a := uint8(255)
			if aMask != 0 {
				a = extractChannel(v, aMask, aShift, aScale)
				if a != 0 {
					allAlphaZero = false
				}
			}
			img.SetNRGBA(x, dstY, color.NRGBA{R: r, G: g, B: b, A: a})
		}
	}
	// Windows GDI screenshots often export V4/V5 32bpp DIBs with all-zero alpha bytes;
	// treat completely zero alpha across the whole image as opaque.
	if allAlphaZero {
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func maskShiftScale(mask uint32) (shift uint, maxVal uint32) {
	if mask == 0 {
		return 0, 0
	}
	for (mask & 1) == 0 {
		mask >>= 1
		shift++
	}
	return shift, mask
}

func extractChannel(v, mask uint32, shift uint, maxVal uint32) uint8 {
	if mask == 0 || maxVal == 0 {
		return 0
	}
	c := (v & mask) >> shift
	if maxVal == 255 {
		return uint8(c)
	}
	return uint8((c * 255) / maxVal)
}
