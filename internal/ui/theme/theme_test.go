package theme

import (
	"image"
	"image/color"
	"testing"
)

func TestForMode(t *testing.T) {
	cases := []struct {
		mode   string
		osDark bool
		want   color.NRGBA
		dark   bool
	}{
		{"dark", false, hex(0x0b141a), true},
		{"dark", true, hex(0x0b141a), true},
		{"light", true, hex(0xeef2f6), false},
		{"light", false, hex(0xeef2f6), false},
		{"system", true, hex(0x0b141a), true},
		{"system", false, hex(0xeef2f6), false},
		{"", true, hex(0x0b141a), true},
		{" System ", false, hex(0xeef2f6), false},
	}
	for _, c := range cases {
		got := ForMode(c.mode, c.osDark)
		if got.Chat != c.want || got.Dark != c.dark {
			t.Errorf("ForMode(%q, %v).Chat = %#v dark=%v, want %#v dark=%v", c.mode, c.osDark, got.Chat, got.Dark, c.want, c.dark)
		}
	}
	light, dark := Light(), Dark()
	if light.Panel != hex(0xffffff) || light.BubbleOut != hex(0xc9f7dc) || light.Border != hex(0xd8e1ea) {
		t.Errorf("light palette mismatch: %+v", light)
	}
	if dark.Panel != hex(0x111b21) || dark.BubbleOut != hex(0x005c4b) || dark.Text != hex(0xe9edef) {
		t.Errorf("dark palette mismatch: %+v", dark)
	}
	if light.Accent != dark.Accent || light.Accent != hex(0x00a884) {
		t.Errorf("accent should be #00a884 in both modes: %v %v", light.Accent, dark.Accent)
	}
}

func TestMixAndAlpha(t *testing.T) {
	white := color.NRGBA{A: 0xff, R: 0xff, G: 0xff, B: 0xff}
	black := color.NRGBA{A: 0xff}
	mid := Mix(white, black, 0.5)
	for _, c := range []uint8{mid.R, mid.G, mid.B} {
		if c < 126 || c > 129 {
			t.Fatalf("Mix(white, black, 0.5) = %v, want ~127", mid)
		}
	}
	if got := Mix(white, black, 0); got != white {
		t.Errorf("Mix t=0 = %v, want white", got)
	}
	if got := Mix(white, black, 1); got != black {
		t.Errorf("Mix t=1 = %v, want black", got)
	}
	if got := Alpha(white, 0x40); got != (color.NRGBA{A: 0x40, R: 0xff, G: 0xff, B: 0xff}) {
		t.Errorf("Alpha = %v", got)
	}
}

func TestNewTheme(t *testing.T) {
	th := NewTheme(Light())
	if th == nil || th.Shaper == nil {
		t.Fatal("NewTheme returned an incomplete theme")
	}
	if th.Face != UIFace || th.Palette.ContrastBg != hex(0x00a884) || th.Palette.Fg != hex(0x0f172a) {
		t.Errorf("theme not built from palette: face=%q palette=%+v", th.Face, th.Palette)
	}
}

func TestIconsRasterize(t *testing.T) {
	icons := map[string]*Icon{
		"minimize": IconMinimize, "maximize": IconMaximize, "close": IconClose, "x": IconX,
		"group": IconGroup, "broadcast": IconBroadcast, "addPeer": IconAddPeer, "search": IconSearch,
		"settings": IconSettings, "pin": IconPin, "volume": IconVolume, "mute": IconMute,
		"folder": IconFolder, "folderPlus": IconFolderPlus, "more": IconMore, "smile": IconSmile,
		"paperclip": IconPaperclip, "file": IconFile, "clock": IconClock, "copy": IconCopy,
		"reply": IconReply, "forward": IconForward, "trash": IconTrash, "check": IconCheck,
		"edit": IconEdit, "arrowDown": IconArrowDown, "chevronLeft": IconChevronLeft, "chevronRight": IconChevronRight,
		"send": IconSend,
	}
	red := color.NRGBA{A: 0xff, R: 0xff}
	for name, ic := range icons {
		img := renderSVG(ic.svg, 24, red)
		if img.Bounds() != image.Rect(0, 0, 24, 24) {
			t.Fatalf("%s: bounds %v", name, img.Bounds())
		}
		covered, solid := 0, 0
		for y := 0; y < 24; y++ {
			for x := 0; x < 24; x++ {
				p := img.RGBAAt(x, y)
				if p.A > 0 {
					covered++
				}
				if p.A == 0xff {
					solid++
				}
				// Premultiplied red: green and blue must stay zero.
				if p.G != 0 || p.B != 0 {
					t.Fatalf("%s: unexpected colour %v at %d,%d", name, p, x, y)
				}
				if p.R > p.A {
					t.Fatalf("%s: not premultiplied %v at %d,%d", name, p, x, y)
				}
			}
		}
		total := 24 * 24
		if covered < total/50 || covered > total*9/10 {
			t.Errorf("%s: implausible coverage %d/%d px", name, covered, total)
		}
		if covered == 0 || (name == "send" && solid == 0) {
			t.Errorf("%s: nothing solid drawn (covered %d, solid %d)", name, covered, solid)
		}
	}
}

func TestIconCacheReusesImages(t *testing.T) {
	blue := color.NRGBA{A: 0xff, B: 0xff}
	a := IconSearch.Image(18, blue)
	b := IconSearch.Image(18, blue)
	if a.Size() != b.Size() || a.Size() != image.Pt(18, 18) {
		t.Errorf("cached image size = %v / %v", a.Size(), b.Size())
	}
	if len(IconSearch.cache) != 1 {
		t.Errorf("expected one cache entry, got %d", len(IconSearch.cache))
	}
	if IconSearch.Image(0, blue).Size() != image.Pt(1, 1) {
		t.Error("zero-size icon should clamp to 1px")
	}
}
