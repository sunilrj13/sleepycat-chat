package ui

import (
	"image"
	"image/color"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"lanmsg/internal/app"
	"lanmsg/internal/storage"
	"lanmsg/internal/ui/emoji"
	"lanmsg/internal/ui/theme"
)

// emojiOps caches the GPU texture of each emoji sprite.
var emojiOps = map[string]paint.ImageOp{}

func emojiImage(glyph string) (paint.ImageOp, bool) {
	glyph = emoji.Normalize(glyph)
	if op, ok := emojiOps[glyph]; ok {
		return op, true
	}
	img, ok := emoji.Lookup(glyph)
	if !ok {
		return paint.ImageOp{}, false
	}
	op := paint.NewImageOp(toRGBA(img))
	emojiOps[glyph] = op
	return op, true
}

// paintSprite draws img scaled into r.
func paintSprite(gtx layout.Context, img paint.ImageOp, r image.Rectangle) {
	sz := img.Size()
	if sz.X == 0 || sz.Y == 0 || r.Dx() <= 0 || r.Dy() <= 0 {
		return
	}
	cl := clip.Rect(r).Push(gtx.Ops)
	off := op.Offset(r.Min).Push(gtx.Ops)
	sx := float32(r.Dx()) / float32(sz.X)
	sy := float32(r.Dy()) / float32(sz.Y)
	sc := op.Affine(f32.Affine2D{}.Scale(f32.Pt(0, 0), f32.Pt(sx, sy))).Push(gtx.Ops)
	img.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	sc.Pop()
	off.Pop()
	cl.Pop()
}

// emojiSprite draws a colour emoji sprite, or the plain glyph when the
// sprite set does not include it.
func emojiSprite(gtx layout.Context, u *UI, glyph string, size unit.Dp) layout.Dimensions {
	px := gtx.Dp(size)
	if img, ok := emojiImage(glyph); ok {
		paintSprite(gtx, img, image.Rect(0, 0, px, px))
		return layout.Dimensions{Size: image.Pt(px, px)}
	}
	return label(gtx, u.th, glyph, unit.Sp(size), u.pal.Text, font.Normal, 1)
}

// layoutBubble paints the message bubble around its content.
func (c *chatState) layoutBubble(gtx layout.Context, u *UI, mv app.MessageView, w *msgWidgets) layout.Dimensions {
	bg := u.pal.BubbleIn
	if mv.IsOutgoing {
		bg = u.pal.BubbleOut
	}
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
			fillRRect(gtx, r, 8, bg)
			if mv.ID == c.highlightID {
				strokeRRect(gtx, r, 8, 2, u.pal.Accent)
			}
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 7, Bottom: 6, Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return c.layoutBubbleBody(gtx, u, mv, w, bg)
			})
		}),
	)
}

// peerName resolves a group sender's display name.
func peerName(u *UI, senderID string) string {
	if it, ok := u.itemByID(senderID); ok {
		return it.Name
	}
	return senderID
}

func (c *chatState) layoutBubbleBody(gtx layout.Context, u *UI, mv app.MessageView, w *msgWidgets, bg color.NRGBA) layout.Dimensions {
	bodyGtx := gtx
	bodyGtx.Constraints.Min = image.Point{}
	maxContentW := bodyGtx.Constraints.Max.X

	var bodyChildren []layout.FlexChild
	if mv.ChatType == "group" && !mv.IsOutgoing {
		bodyChildren = append(bodyChildren, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: 2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, u.th, peerName(u, mv.SenderID), 11, u.pal.AccentDark, font.Bold, 1)
			})
		}))
	}
	if mv.IsDeleted {
		italic := theme.Font(font.Normal)
		italic.Style = font.Italic
		bodyChildren = append(bodyChildren, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return labelFont(gtx, u.th, "Message deleted", 13, u.pal.TextMuted, italic, 1)
		}))
	} else {
		if mv.ReplyPreview != "" {
			bodyChildren = append(bodyChildren, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layoutQuote(gtx, u, mv.ReplyPreview)
				})
			}))
		}
		switch {
		case mv.TransferID != "" && mv.Transfer != nil:
			bodyChildren = append(bodyChildren, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return c.layoutFileCard(gtx, u, mv, w)
			}))
		default:
			if w.rawBody != mv.Body {
				w.rawBody = mv.Body
				w.codeText, w.isCode = ExtractCodeBlock(mv.Body)
			}
			if w.isCode {
				code := w.codeText
				bodyChildren = append(bodyChildren, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layoutCodeCard(gtx, u, code, w)
					})
				}))
			} else {
				bodyChildren = append(bodyChildren, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return w.layoutText(gtx, u, mv.Body, bg)
				}))
			}
		}
	}

	// Lay out the message content first to know its natural width, so the
	// timestamp row aligns to the content width instead of stretching the
	// bubble to maxW.
	bodyRec := op.Record(gtx.Ops)
	bodyDims := layout.Flex{Axis: layout.Vertical}.Layout(bodyGtx, bodyChildren...)
	bodyCall := bodyRec.Stop()

	metaGtx := bodyGtx
	metaRec := op.Record(gtx.Ops)
	metaDims := layout.Inset{Top: 3}.Layout(metaGtx, func(gtx layout.Context) layout.Dimensions {
		var row []layout.FlexChild
		if mv.IsEdited && !mv.IsDeleted {
			row = append(row, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, u.th, "edited", 10, u.pal.TextMuted, font.Normal, 1)
			}), hgap(4))
		}
		row = append(row, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, u.th, formatTime(mv.CreatedAt), 11, u.pal.TextMuted, font.Normal, 1)
		}))
		if mv.IsOutgoing && !mv.IsDeleted {
			row = append(row, hgap(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layoutTicks(gtx, u, mv.Status)
			}))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, row...)
	})
	metaCall := metaRec.Stop()

	bubbleW := max(bodyDims.Size.X, metaDims.Size.X)
	if minW := gtx.Dp(56); bubbleW < minW {
		bubbleW = minW
	}
	if bubbleW > maxContentW {
		bubbleW = maxContentW
	}

	bodyCall.Add(gtx.Ops)
	metaX := bubbleW - metaDims.Size.X
	if metaX < 0 {
		metaX = 0
	}
	off := op.Offset(image.Pt(metaX, bodyDims.Size.Y)).Push(gtx.Ops)
	metaCall.Add(gtx.Ops)
	off.Pop()

	return layout.Dimensions{Size: image.Pt(bubbleW, bodyDims.Size.Y+metaDims.Size.Y)}
}

type linkSpan struct {
	start int
	end   int
	url   string
	click widget.Clickable
}

var urlPattern = regexp.MustCompile(`https?://[^\s<>"{}|\\^` + "`" + `]+|www\.[^\s<>"{}|\\^` + "`" + `]+`)

func findLinks(text string) []linkSpan {
	matches := urlPattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return nil
	}
	links := make([]linkSpan, 0, len(matches))
	for _, m := range matches {
		raw := text[m[0]:m[1]]
		trimmed := strings.TrimRight(raw, ".,!?;:)'\"")
		if trimmed == "" {
			continue
		}
		href := trimmed
		if strings.HasPrefix(strings.ToLower(href), "www.") {
			href = "https://" + href
		}
		startRune := utf8.RuneCountInString(text[:m[0]])
		endRune := startRune + utf8.RuneCountInString(trimmed)
		links = append(links, linkSpan{
			start: startRune,
			end:   endRune,
			url:   href,
		})
	}
	return links
}

func openURL(raw string) {
	lower := strings.ToLower(raw)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", raw)
	case "darwin":
		cmd = exec.Command("open", raw)
	default:
		cmd = exec.Command("xdg-open", raw)
	}
	_ = cmd.Start()
}

func findEmojiPositions(text string) []emojiPos {
	runs := emoji.SplitRuns(text)
	if len(runs) == 0 {
		return nil
	}
	var out []emojiPos
	pos := 0
	for _, r := range runs {
		if r.Emoji != "" {
			n := utf8.RuneCountInString(r.Emoji)
			out = append(out, emojiPos{rune: pos, end: pos + n, glyph: r.Emoji})
			pos += n
		} else {
			pos += utf8.RuneCountInString(r.Text)
		}
	}
	return out
}

// layoutText draws selectable bubble text with colour emoji sprites painted
// over their placeholder glyphs and clickable, underlined URL links.
func (w *msgWidgets) layoutText(gtx layout.Context, u *UI, text string, bg color.NRGBA) layout.Dimensions {
	text = emoji.Normalize(text)
	if w.text != text {
		w.text = text
		w.sel.SetText(text)
		w.emojiAt = findEmojiPositions(text)
		w.links = findLinks(text)
	}
	rec := op.Record(gtx.Ops)
	paint.ColorOp{Color: u.pal.Text}.Add(gtx.Ops)
	textOp := rec.Stop()
	rec = op.Record(gtx.Ops)
	paint.ColorOp{Color: theme.Alpha(u.pal.Accent, 0x60)}.Add(gtx.Ops)
	selOp := rec.Stop()
	dims := w.sel.Layout(gtx, u.th.Shaper, theme.Font(font.Normal), 14, textOp, selOp)

	ulH := gtx.Dp(1)
	if ulH < 1 {
		ulH = 1
	}
	for i := range w.links {
		lk := &w.links[i]
		if lk.click.Clicked(gtx) {
			openURL(lk.url)
		}
		w.regions = w.sel.Regions(lk.start, lk.end, w.regions[:0])
		for _, reg := range w.regions {
			b := reg.Bounds
			if b.Dx() <= 0 || b.Dy() <= 0 {
				continue
			}
			ulY := b.Max.Y - reg.Baseline + gtx.Dp(2)
			fillRect(gtx, image.Rect(b.Min.X, ulY, b.Max.X, ulY+ulH), u.pal.AccentDark)

			off := op.Offset(b.Min).Push(gtx.Ops)
			cl := clip.Rect(image.Rect(0, 0, b.Dx(), b.Dy())).Push(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
			lk.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Pt(b.Dx(), b.Dy())}
			})
			cl.Pop()
			off.Pop()
		}
	}

	em := gtx.Sp(14)
	for _, e := range w.emojiAt {
		img, ok := emojiImage(e.glyph)
		if !ok {
			continue
		}
		w.regions = w.sel.Regions(e.rune, e.end, w.regions[:0])
		for _, reg := range w.regions {
			b := reg.Bounds
			// Centre the sprite on the placeholder's advance and hide the
			// fallback glyph underneath it with the bubble colour.
			r := image.Rect(b.Min.X+(b.Dx()-em)/2, b.Max.Y-reg.Baseline-em*4/5, 0, 0)
			r.Max = r.Min.Add(image.Pt(em, em))
			fillRect(gtx, image.Rect(b.Min.X-1, r.Min.Y-1, b.Max.X+1, r.Max.Y+1), bg)
			paintSprite(gtx, img, r)
		}
	}
	return dims
}

// layoutQuote is the quoted message inside a reply.
func layoutQuote(gtx layout.Context, u *UI, text string) layout.Dimensions {
	qbg := theme.Mix(u.pal.Header, color.NRGBA{}, 0.4)
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
			fillRRect(gtx, r, 4, qbg)
			fillRect(gtx, image.Rect(0, 0, gtx.Dp(3), r.Max.Y), u.pal.Accent)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 4, Bottom: 4, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, u.th, text, 12, u.pal.TextMuted, font.Normal, 0)
			})
		}),
	)
}

// layoutCodeCard shows detected code with a "Copy code" chip.
func layoutCodeCard(gtx layout.Context, u *UI, code string, w *msgWidgets) layout.Dimensions {
	if w.copyCode.Clickable.Clicked(gtx) {
		u.copyText(code)
		u.toast("sent", "Copied", "Code copied")
	}
	cbg := theme.Mix(u.pal.Header, color.NRGBA{}, 0.2)
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
			fillRRect(gtx, r, 6, cbg)
			strokeRRect(gtx, r, 6, 1, u.pal.Border)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 6, Bottom: 6, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				codeRec := op.Record(gtx.Ops)
				codeDims := layout.Inset{Top: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return labelMono(gtx, u.th, code, 12, u.pal.Text)
				})
				codeCall := codeRec.Stop()

				btnRec := op.Record(gtx.Ops)
				btnDims := w.copyCode.Layout(gtx, u.pal, u.th)
				btnCall := btnRec.Stop()

				cardW := max(codeDims.Size.X, btnDims.Size.X)
				btnX := cardW - btnDims.Size.X
				if btnX < 0 {
					btnX = 0
				}
				offBtn := op.Offset(image.Pt(btnX, 0)).Push(gtx.Ops)
				btnCall.Add(gtx.Ops)
				offBtn.Pop()

				offCode := op.Offset(image.Pt(0, btnDims.Size.Y)).Push(gtx.Ops)
				codeCall.Add(gtx.Ops)
				offCode.Pop()

				return layout.Dimensions{Size: image.Pt(cardW, btnDims.Size.Y+codeDims.Size.Y)}
			})
		}),
	)
}

// layoutFileCard shows an image preview, the file name and size, the
// transfer status, Show/Cancel and a progress bar.
func (c *chatState) layoutFileCard(gtx layout.Context, u *UI, mv app.MessageView, w *msgWidgets) layout.Dimensions {
	tr := mv.Transfer
	prog, hasProg := c.progress[tr.TransferID]
	status := tr.Status
	if hasProg {
		status = prog.Status
	}
	fileIcon := theme.IconFile
	if tr.IsFolder {
		fileIcon = theme.IconFolder
	}
	if w.show.Clickable.Clicked(gtx) {
		u.svc.OpenPath(tr.LocalPath)
	}
	if w.copyImg.Clickable.Clicked(gtx) && tr.LocalPath != "" {
		u.copyImageFile(tr.LocalPath)
	}
	if w.cancel.Clickable.Clicked(gtx) {
		u.svc.CancelTransfer(tr.TransferID)
	}
	if !tr.IsFolder && isImageFile(tr.FileName) && tr.LocalPath != "" && w.thumb.Clicked(gtx) {
		u.modal.openLightbox(tr.TransferID)
	}

	minW := gtx.Dp(220)
	if minW > gtx.Constraints.Max.X {
		minW = gtx.Constraints.Max.X
	}
	gtx.Constraints.Min.X = minW
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if tr.IsFolder || !isImageFile(tr.FileName) || tr.LocalPath == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return c.layoutThumb(gtx, u, tr, w)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			infoContent := func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return fileIcon.Layout(gtx, 14, u.pal.Text)
							}),
							hgap(6),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return label(gtx, u.th, tr.FileName, 13, u.pal.Text, font.Medium, 1)
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, u.th, formatBytes(tr.Size)+" · "+status, 11, u.pal.TextMuted, font.Normal, 1)
					}),
				)
			}
			row := []layout.FlexChild{
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if tr.IsFolder || !isImageFile(tr.FileName) || tr.LocalPath == "" {
						return infoContent(gtx)
					}
					return passClickable(gtx, &w.thumb, func(gtx layout.Context) layout.Dimensions {
						d := infoContent(gtx)
						cl := clip.Rect(image.Rect(0, 0, d.Size.X, d.Size.Y)).Push(gtx.Ops)
						pointer.CursorPointer.Add(gtx.Ops)
						cl.Pop()
						return d
					})
				}),
			}
			if tr.WarningExec && !tr.IsOutgoing {
				row = append(row, hgap(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 2, Bottom: 2, Left: 6, Right: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Stack{}.Layout(gtx,
							layout.Expanded(func(gtx layout.Context) layout.Dimensions {
								fillRRect(gtx, image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y), 4, u.pal.Warn)
								return layout.Dimensions{Size: gtx.Constraints.Min}
							}),
							layout.Stacked(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, u.th, "Executable", 10, darkText, font.Bold, 1)
							}),
						)
					})
				}))
			}
			switch {
			case tr.LocalPath != "" && (status == "done" || tr.IsOutgoing):
				if !tr.IsFolder && isImageFile(tr.FileName) {
					row = append(row, hgap(6), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return w.copyImg.Layout(gtx, u.pal, u.th)
					}))
				}
				row = append(row, hgap(6), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return w.show.Layout(gtx, u.pal, u.th)
				}))
			case status == "sending" || status == "receiving" || status == "queued":
				row = append(row, hgap(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return w.cancel.Layout(gtx, u.pal, u.th)
				}))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, row...)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !hasProg || prog.TotalBytes <= 0 || (prog.Status != "sending" && prog.Status != "receiving") {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return progressBar(gtx, float32(prog.BytesDone)/float32(prog.TotalBytes), u.pal.Border, u.pal.Accent)
			})
		}),
	)
}

// layoutThumb shows the cached preview of an image transfer and opens the
// lightbox when clicked.
func (c *chatState) layoutThumb(gtx layout.Context, u *UI, tr *storage.TransferRecord, w *msgWidgets) layout.Dimensions {
	key := tr.TransferID
	img, sz, ok := u.media.Get(key)
	if !ok {
		u.media.Request(key, tr.LocalPath, func(d decodedImage) { u.Post("ui:media", d) })
		r := image.Rect(0, 0, gtx.Dp(120), gtx.Dp(90))
		fillRRect(gtx, r, 6, theme.Mix(u.pal.Header, color.NRGBA{}, 0.2))
		return layout.Dimensions{Size: r.Size()}
	}
	if frames, totalMs, gifSz, isGIF := u.media.GIF(key); isGIF {
		var nextIn = activeFrameNext(gtx, frames, totalMs, &img)
		_ = nextIn
		if gifSz.X > 0 && gifSz.Y > 0 {
			sz = gifSz
		}
	}
	bw, bh := sz.X, sz.Y
	maxBoxW := gtx.Constraints.Max.X
	if capW := gtx.Dp(260); maxBoxW > capW {
		maxBoxW = capW
	}
	maxBoxH := gtx.Dp(200)
	if gtx.Constraints.Max.Y > 0 && maxBoxH > gtx.Constraints.Max.Y {
		maxBoxH = gtx.Constraints.Max.Y
	}
	if bw > 0 && bh > 0 {
		// Scale to a comfortable dp display size while capping upscaling to 2x.
		targetW := gtx.Dp(unit.Dp(bw))
		targetH := gtx.Dp(unit.Dp(bh))
		if targetW > bw*2 {
			targetW = bw * 2
			targetH = bh * 2
		}
		bw, bh = targetW, targetH
	}
	if bw > maxBoxW && bw > 0 {
		bh = bh * maxBoxW / bw
		bw = maxBoxW
	}
	if bh > maxBoxH && bh > 0 {
		bw = bw * maxBoxH / bh
		bh = maxBoxH
	}
	return passClickable(gtx, &w.thumb, func(gtx layout.Context) layout.Dimensions {
		cl := clip.UniformRRect(image.Rect(0, 0, bw, bh), gtx.Dp(6)).Push(gtx.Ops)
		paintSprite(gtx, img, image.Rect(0, 0, bw, bh))
		pointer.CursorPointer.Add(gtx.Ops)
		cl.Pop()
		return layout.Dimensions{Size: image.Pt(bw, bh)}
	})
}

// progressBar is the 5px transfer progress track.
func progressBar(gtx layout.Context, frac float32, track, fill color.NRGBA) layout.Dimensions {
	w := gtx.Constraints.Max.X
	h := gtx.Dp(5)
	fw := int(float32(w) * frac)
	if fw > w {
		fw = w
	}
	if fw < h && frac > 0 {
		fw = h
	}
	fillRRect(gtx, image.Rect(0, 0, w, h), 99, track)
	if fw > 0 {
		fillRRect(gtx, image.Rect(0, 0, fw, h), 99, fill)
	}
	return layout.Dimensions{Size: image.Pt(w, h)}
}

// layoutReactions shows one pill per emoji with its count.
func (c *chatState) layoutReactions(gtx layout.Context, u *UI, mv app.MessageView, w *msgWidgets) layout.Dimensions {
	order, counts := reactionCounts(mv.Reactions)
	children := make([]layout.FlexChild, 0, len(order)*2)
	for i, g := range order {
		if i > 0 {
			children = append(children, hgap(4))
		}
		n := counts[i]
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutReactionPill(gtx, u, mv, w, g, n)
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

func layoutReactionPill(gtx layout.Context, u *UI, mv app.MessageView, w *msgWidgets, glyph string, n int) layout.Dimensions {
	rc, ok := w.react[glyph]
	if !ok {
		rc = new(widget.Clickable)
		w.react[glyph] = rc
	}
	if rc.Clicked(gtx) {
		u.svc.ReactToMessage(u.activeID, mv.ID, glyph)
	}
	return passClickable(gtx, rc, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: 1, Bottom: 1, Left: 7, Right: 7}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Stack{}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
					fillRRect(gtx, r, 999, u.pal.Panel)
					strokeRRect(gtx, r, 999, 1, u.pal.Border)
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					children := []layout.FlexChild{
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return emojiSprite(gtx, u, glyph, 14)
						}),
					}
					if n > 1 {
						children = append(children, hgap(3), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, u.th, itoa(n), 12, u.pal.Text, font.Normal, 1)
						}))
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
				}),
			)
		})
	})
}

// layoutTicks draws the outgoing status: a clock while queued, one check
// when sent, two when delivered (grey) or read (blue).
func layoutTicks(gtx layout.Context, u *UI, status string) layout.Dimensions {
	switch status {
	case "queued":
		return theme.IconClock.Layout(gtx, 12, u.pal.TextMuted)
	case "sent":
		return theme.IconCheck.Layout(gtx, 12, u.pal.TextMuted)
	case "delivered", "read":
		col := u.pal.TextMuted
		if status == "read" {
			col = u.pal.Tick
		}
		dims := layout.Stack{}.Layout(gtx,
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return theme.IconCheck.Layout(gtx, 12, col)
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				off := op.Offset(image.Pt(gtx.Dp(3), 0)).Push(gtx.Ops)
				d := theme.IconCheck.Layout(gtx, 12, col)
				off.Pop()
				return d
			}),
		)
		dims.Size.X += gtx.Dp(3)
		return dims
	}
	return layout.Dimensions{}
}
