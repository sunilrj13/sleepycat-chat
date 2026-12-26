package tray

import (
	"bytes"
	"testing"
)

func TestTrayIconsAndTooltip(t *testing.T) {
	for name, icon := range map[string][]byte{"default": IconPNG, "unread": UnreadPNG} {
		if len(icon) < 8 || !bytes.Equal(icon[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
			t.Fatalf("%s icon is not a valid PNG", name)
		}
	}
	if len(IconICO) < 4 || IconICO[0] != 0 || IconICO[1] != 0 || IconICO[2] != 1 || IconICO[3] != 0 {
		t.Fatal("default icon is not a valid ICO")
	}
	if got := FormatTooltip(0); got != "Sleepy Cat Chat" {
		t.Fatalf("expected Sleepy Cat Chat, got %q", got)
	}
	if got := FormatTooltip(3); got != "Sleepy Cat Chat (3 unread)" {
		t.Fatalf("unexpected unread tooltip: %q", got)
	}
	p, ico := RenderUnreadIcon(2)
	if !bytes.Equal(p, UnreadPNG) || len(ico) < 4 || ico[2] != 1 {
		t.Fatal("unread icon renderer did not return the excited cat icon")
	}
}
