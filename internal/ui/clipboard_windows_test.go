//go:build windows

package ui

import (
	"bytes"
	"encoding/binary"
	"image/color"
	"image/png"
	"testing"
)

func makeTest32DIB(w, h int32, biSize uint32, compression uint32, topDown bool, bgra [4]byte) []byte {
	absH := int(h)
	if absH < 0 {
		absH = -absH
	}
	rawH := h
	if topDown && rawH > 0 {
		rawH = -rawH
	}
	extra := 0
	if biSize == 40 && compression == biBitfields {
		extra = 12
	}
	dib := make([]byte, int(biSize)+extra+int(w)*absH*4)
	binary.LittleEndian.PutUint32(dib[0:4], biSize)
	binary.LittleEndian.PutUint32(dib[4:8], uint32(w))
	binary.LittleEndian.PutUint32(dib[8:12], uint32(rawH))
	binary.LittleEndian.PutUint16(dib[12:14], 1)
	binary.LittleEndian.PutUint16(dib[14:16], 32)
	binary.LittleEndian.PutUint32(dib[16:20], compression)
	if compression == biBitfields {
		binary.LittleEndian.PutUint32(dib[40:44], 0x00FF0000)
		binary.LittleEndian.PutUint32(dib[44:48], 0x0000FF00)
		binary.LittleEndian.PutUint32(dib[48:52], 0x000000FF)
		if biSize >= 56 {
			binary.LittleEndian.PutUint32(dib[52:56], 0xFF000000)
		}
	}
	pixOff := int(biSize) + extra
	for i := 0; i < int(w)*absH; i++ {
		copy(dib[pixOff+i*4:], bgra[:])
	}
	return dib
}

func TestDecodeDIBToPNG_TopDownAndOpaqueZeroAlpha(t *testing.T) {
	// Top-down 32bpp V5 DIB with BGRX pixels (alpha=0 from GDI screenshot).
	dib := makeTest32DIB(4, 3, 124, biBitfields, true, [4]byte{0x10, 0x80, 0xF0, 0x00})
	pngBytes, err := decodeDIBToPNG(dib)
	if err != nil {
		t.Fatalf("decodeDIBToPNG failed: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 4 || b.Dy() != 3 {
		t.Fatalf("unexpected bounds: %v", b)
	}
	got := color.NRGBAModel.Convert(img.At(1, 1)).(color.NRGBA)
	if got.R != 0xF0 || got.G != 0x80 || got.B != 0x10 || got.A != 0xFF {
		t.Fatalf("unexpected pixel: %+v", got)
	}
}

func TestDecodeDIBToPNG_BottomUpInfoHeaderBitfields(t *testing.T) {
	// 40-byte BITMAPINFOHEADER with BI_BITFIELDS (common Windows app format).
	dib := makeTest32DIB(2, 2, 40, biBitfields, false, [4]byte{0x33, 0x66, 0x99, 0x00})
	pngBytes, err := decodeDIBToPNG(dib)
	if err != nil {
		t.Fatalf("decodeDIBToPNG failed: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
	if got.R != 0x99 || got.G != 0x66 || got.B != 0x33 || got.A != 0xFF {
		t.Fatalf("unexpected pixel: %+v", got)
	}
}
