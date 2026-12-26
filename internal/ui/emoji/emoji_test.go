package emoji

import (
	"reflect"
	"testing"
)

func TestSupportedHasSixteenSprites(t *testing.T) {
	if len(Supported) != 16 {
		t.Fatalf("Supported = %d entries, want 16", len(Supported))
	}
	for _, e := range Supported {
		img, ok := Lookup(e.Glyph)
		if !ok {
			t.Errorf("Lookup(%q) not found", e.Glyph)
			continue
		}
		if b := img.Bounds(); b.Dx() != 32 || b.Dy() != 32 {
			t.Errorf("%s sprite is %dx%d, want 32x32", e.Name, b.Dx(), b.Dy())
		}
		if len(e.PNG) == 0 {
			t.Errorf("%s has empty PNG", e.Name)
		}
	}
}

func TestLookupCanonicalizesHeart(t *testing.T) {
	withSel, ok1 := Lookup("❤️")
	noSel, ok2 := Lookup("❤")
	if !ok1 || !ok2 {
		t.Fatalf("heart lookup: with selector %v, without %v", ok1, ok2)
	}
	if withSel != noSel {
		t.Fatal("❤ and ❤️ should resolve to the same sprite")
	}
	if _, ok := Lookup("😎"); ok {
		t.Fatal("unsupported emoji should not resolve")
	}
	if got := Normalize("❤"); got != "❤️" {
		t.Fatalf("Normalize(❤) = %q, want ❤️", got)
	}
}

func TestSplitRunsKeepsOrder(t *testing.T) {
	got := SplitRuns("nice 👍 work ❤️")
	want := []Run{
		{Text: "nice "},
		{Emoji: "👍"},
		{Text: " work "},
		{Emoji: "❤️"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SplitRuns = %+v, want %+v", got, want)
	}
}

func TestSplitRunsEdgeCases(t *testing.T) {
	if got := SplitRuns(""); len(got) != 0 {
		t.Errorf("empty text gave %+v, want no runs", got)
	}
	if got := SplitRuns("plain text"); len(got) != 1 || got[0].Text != "plain text" {
		t.Errorf("plain text gave %+v", got)
	}
	// Heart without the variation selector still becomes the canonical emoji.
	got := SplitRuns("❤")
	if len(got) != 1 || got[0].Emoji != "❤️" {
		t.Errorf("bare heart gave %+v, want one ❤️ emoji run", got)
	}
	// Adjacent emoji each get their own run.
	got = SplitRuns("👍👍")
	if len(got) != 2 || got[0].Emoji != "👍" || got[1].Emoji != "👍" {
		t.Errorf("adjacent emoji gave %+v", got)
	}
	// Unsupported characters remain plain text.
	got = SplitRuns("a😎b")
	if len(got) != 1 || got[0].Text != "a😎b" {
		t.Errorf("unsupported emoji gave %+v", got)
	}
	// Reassembling the runs must reproduce the input.
	const src = "😀 hi 🙏 ok 🚀 end"
	var rebuilt string
	for _, r := range SplitRuns(src) {
		rebuilt += r.Text + r.Emoji
	}
	if rebuilt != src {
		t.Errorf("rebuilt %q != source %q", rebuilt, src)
	}
}
