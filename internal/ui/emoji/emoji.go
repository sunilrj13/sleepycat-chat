// Package emoji embeds the sixteen color emoji PingBox uses for reactions and
// the composer picker, and splits message text into plain/emoji runs so the UI
// can paint the sprites inline.
package emoji

import (
	"bytes"
	"embed"
	"image"
	"image/png"
	"sort"
	"strings"
	"unicode/utf8"
)

//go:embed assets/*.png
var assets embed.FS

// Entry is one supported emoji: its glyph as stored in messages and
// reactions, a short name, and the embedded 32x32 PNG sprite.
type Entry struct {
	Glyph string
	Name  string
	PNG   []byte

	img image.Image
}

// Run is a piece of a message body: either plain text or one supported emoji.
type Run struct {
	Text  string
	Emoji string
}

var (
	// Supported lists the emoji in picker order.
	Supported []Entry
	byGlyph   = map[string]*Entry{}
	// glyphs sorted longest-first so multi-rune emoji match before prefixes.
	glyphs []string
)

// ordered like the emoji picker in the previous web UI
var catalog = []struct {
	glyph string
	name  string
	file  string
}{
	{"😀", "grinning", "1f600.png"},
	{"😂", "joy", "1f602.png"},
	{"👍", "thumbsup", "1f44d.png"},
	{"❤️", "heart", "2764.png"},
	{"🙏", "pray", "1f64f.png"},
	{"🎉", "party", "1f389.png"},
	{"🔥", "fire", "1f525.png"},
	{"🚀", "rocket", "1f680.png"},
	{"👏", "clap", "1f44f.png"},
	{"😮", "open_mouth", "1f62e.png"},
	{"😢", "cry", "1f622.png"},
	{"🤝", "handshake", "1f91d.png"},
	{"📎", "paperclip", "1f4ce.png"},
	{"📁", "folder", "1f4c1.png"},
	{"✅", "check", "2705.png"},
	{"🕒", "clock3", "1f552.png"},
}

func init() {
	for _, c := range catalog {
		data, err := assets.ReadFile("assets/" + c.file)
		if err != nil {
			panic("emoji: missing asset " + c.file + ": " + err.Error())
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			panic("emoji: bad asset " + c.file + ": " + err.Error())
		}
		Supported = append(Supported, Entry{Glyph: c.glyph, Name: c.name, PNG: data, img: img})
	}
	// Registered after the loop so the slice never moves under the pointers.
	for i := range Supported {
		e := &Supported[i]
		byGlyph[e.Glyph] = e
		// "❤" without the variation selector is the same emoji.
		if strings.HasSuffix(e.Glyph, "\ufe0f") {
			byGlyph[strings.TrimSuffix(e.Glyph, "\ufe0f")] = e
		}
	}
	for g := range byGlyph {
		glyphs = append(glyphs, g)
	}
	sort.Slice(glyphs, func(i, j int) bool { return len(glyphs[i]) > len(glyphs[j]) })
}

// Normalize maps an equivalent spelling of a supported emoji (❤ vs ❤️) to
// the canonical glyph, so reactions from other clients resolve to a sprite.
func Normalize(glyph string) string {
	if e, ok := byGlyph[glyph]; ok {
		return e.Glyph
	}
	return glyph
}

// Lookup returns the decoded sprite for a supported emoji glyph.
func Lookup(glyph string) (image.Image, bool) {
	e, ok := byGlyph[glyph]
	if !ok {
		return nil, false
	}
	return e.img, true
}

// IsSupported reports whether the glyph has an embedded sprite.
func IsSupported(glyph string) bool {
	_, ok := byGlyph[glyph]
	return ok
}

// Sprite returns the decoded sprite, shared and not to be mutated.
func (e *Entry) Sprite() image.Image { return e.img }

// SplitRuns breaks text into plain runs and single supported emoji, keeping
// the original order. Unsupported characters stay inside the text runs.
func SplitRuns(text string) []Run {
	var runs []Run
	var sb strings.Builder
	flush := func() {
		if sb.Len() > 0 {
			runs = append(runs, Run{Text: sb.String()})
			sb.Reset()
		}
	}
	for i := 0; i < len(text); {
		matched := false
		for _, g := range glyphs {
			if strings.HasPrefix(text[i:], g) {
				flush()
				runs = append(runs, Run{Emoji: byGlyph[g].Glyph})
				i += len(g)
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		_, size := utf8.DecodeRuneInString(text[i:])
		sb.WriteString(text[i : i+size])
		i += size
	}
	flush()
	return runs
}
