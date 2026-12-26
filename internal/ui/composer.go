package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"github.com/ncruces/zenity"
	"golang.design/x/clipboard"

	"lanmsg/internal/app"
	"lanmsg/internal/ui/emoji"
	"lanmsg/internal/ui/theme"
)

// dropMimes are the clipboard formats accepted by the chat drop zone.
var dropMimes = []string{"text/uri-list", "text/plain"}

// pendingItem is a staged attachment with its remove button and preview click.
type pendingItem struct {
	att     PendingAttachment
	preview widget.Clickable
	remove  widget.Clickable
}

// composerState is the message input row and its staged attachments.
type composerState struct {
	editor                         TextField
	emojiBtn, attachBtn, folderBtn IconButton
	send                           widget.Clickable
	cancelReply                    widget.Clickable
	clearPending                   Button
	emojiBtns                      []widget.Clickable
	emojiOpen                      bool
	emojiBgTag                     struct{}

	pending     []pendingItem
	pendingList layout.List
	replyTo     *app.MessageView
	editingMsg  *app.MessageView
	drafts      map[string]string

	// typing is the peers' typing state per chat (from "typing:update").
	typing map[string]bool
	// selfTyping tracks our own typing indicator and its stop timer.
	selfTyping  map[string]bool
	typingSeq   uint64
	typingTimer *time.Timer

	// shiftEnter remembers a Shift+Return press so it inserts a newline
	// instead of sending.
	shiftEnter   bool
	justPasted   bool
	focusPending bool
	// cached emoji positions for the composer editor text
	lastText    string
	cachedEmoji []emojiPos
	// dropping lights the drop overlay while a drag hovers the chat pane.
	dropping bool
	dropTag  struct{}
}

func newComposerState() composerState {
	c := composerState{typing: map[string]bool{}, selfTyping: map[string]bool{}, drafts: map[string]string{}}
	c.editor.MultiLine = true
	c.editor.Style = FieldComposer
	c.pendingList.Axis = layout.Horizontal
	c.emojiBtn = IconButton{Icon: theme.IconSmile, Diameter: 38}
	c.attachBtn = IconButton{Icon: theme.IconPaperclip, Diameter: 38}
	c.folderBtn = IconButton{Icon: theme.IconFolderPlus, Diameter: 38}
	c.clearPending = Button{Text: "Clear", Style: ButtonSecondary}
	c.emojiBtns = make([]widget.Clickable, len(emoji.Supported))
	return c
}

// addPending stages an attachment (file, folder or pasted image).
func (c *composerState) addPending(att PendingAttachment) {
	c.pending = append(c.pending, pendingItem{att: att})
}

type pendingThumb struct {
	Path  string
	Thumb image.Image
}

// addPaths stages files or folders chosen by a picker or dropped on the chat.
func (c *composerState) addPaths(paths []string) {
	c.addPathsAsync(paths, nil)
}

// addPathsAsync stages files or folders and decodes image thumbnails off the UI thread.
func (c *composerState) addPathsAsync(paths []string, post func(ev string, data any)) {
	for _, p := range paths {
		if p == "" {
			continue
		}
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		name := baseName(p)
		if st.IsDir() {
			c.addPending(PendingAttachment{Kind: AttachPath, FileName: name, Path: p, SizeText: "Folder"})
			continue
		}
		att := PendingAttachment{Kind: AttachPath, FileName: name, Path: p, SizeText: formatBytes(st.Size())}
		c.addPending(att)
		if isImageFile(name) && st.Size() <= maxPreviewBytes {
			if post == nil {
				if d := decodePreview(p); d.Thumb != nil {
					c.pending[len(c.pending)-1].att.Thumb = d.Thumb
					c.pending[len(c.pending)-1].att.ThumbOp = paint.NewImageOp(toRGBA(d.Thumb))
				}
			} else {
				imgPath := p
				go func() {
					if d := decodePreview(imgPath); d.Thumb != nil {
						post("ui:pending-thumb", pendingThumb{Path: imgPath, Thumb: d.Thumb})
					}
				}()
			}
		}
	}
}

// send delivers the typed text (as a reply when replying) and the staged
// attachments, then clears the composer.
func (c *composerState) submit(u *UI) {
	chat := u.activeID
	if chat == "" {
		return
	}
	body := strings.TrimSpace(c.editor.Editor.Text())
	if c.editingMsg != nil {
		if body == "" {
			return
		}
		if err := u.svc.EditMessage(chat, c.editingMsg.ID, body); err != nil {
			u.toast("error", "Edit failed", err.Error())
			return
		}
		c.editingMsg = nil
		c.editor.Editor.SetText("")
		delete(c.drafts, chat)
		c.stopTyping(u)
		return
	}
	if body == "" && len(c.pending) == 0 {
		return
	}
	if body != "" {
		replyID := ""
		if c.replyTo != nil {
			replyID = c.replyTo.ID
		}
		u.svc.SendMessage(chat, body, replyID)
	}
	paths := make([]string, 0, len(c.pending))
	for _, p := range c.pending {
		if p.att.Kind == AttachBytes {
			u.svc.SendBytesAsFile(chat, p.att.FileName, base64.StdEncoding.EncodeToString(p.att.PNGBytes))
			continue
		}
		paths = append(paths, p.att.Path)
	}
	if len(paths) > 0 {
		u.svc.SendFiles(chat, paths)
	}
	c.editor.Editor.SetText("")
	delete(c.drafts, chat)
	c.pending = nil
	c.replyTo = nil
	c.stopTyping(u)
}

// startTyping announces typing and arms the 1.8s stop timer, like the web
// composer's keydown handler.
func (c *composerState) startTyping(u *UI) {
	chat := u.activeID
	if chat == "" {
		return
	}
	if !c.selfTyping[chat] {
		c.selfTyping[chat] = true
		u.svc.SendTyping(chat, true)
	}
	c.typingSeq++
	seq := c.typingSeq
	if c.typingTimer != nil {
		c.typingTimer.Stop()
	}
	c.typingTimer = time.AfterFunc(1800*time.Millisecond, func() {
		u.Post("ui:typing-stop", seq)
	})
}

// stopTyping withdraws the typing indicator.
func (c *composerState) stopTyping(u *UI) {
	if c.typingTimer != nil {
		c.typingTimer.Stop()
		c.typingTimer = nil
	}
	for chat, on := range c.selfTyping {
		if on {
			u.svc.SendTyping(chat, false)
		}
		delete(c.selfTyping, chat)
	}
}

// handleKeys processes the paste shortcut and remembers Shift+Return.
func (c *composerState) handleKeys(gtx layout.Context, u *UI) {
	if u.modal.kind == modalNone && !gtx.Focused(&u.sb.search.Editor) && !gtx.Focused(&u.modal.searchInput.Editor) {
		for {
			ev, ok := gtx.Event(key.Filter{
				Required: key.ModShortcut,
				Optional: key.ModShift | key.ModSuper,
				Name:     key.Name("V"),
			})
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
				u.pasteClipboard()
			}
		}
	}
	for _, name := range []key.Name{key.NameReturn, key.NameEnter} {
		for {
			ev, ok := gtx.Event(key.Filter{Focus: &c.editor.Editor, Name: name, Required: key.ModShift})
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
				c.shiftEnter = true
			}
		}
	}
}

// editorEvents sends on Return and reports typing on every change.
func (c *composerState) editorEvents(gtx layout.Context, u *UI) {
	for {
		ev, ok := c.editor.Editor.Update(gtx)
		if !ok {
			return
		}
		if _, ok := ev.(widget.ChangeEvent); !ok {
			continue
		}
		if c.justPasted {
			c.justPasted = false
			c.shiftEnter = false
			c.startTyping(u)
			continue
		}
		text := c.editor.Editor.Text()
		if !c.shiftEnter && strings.HasSuffix(text, "\n") {
			// Return sends; the newline it inserted is removed.
			c.editor.Editor.SetText(strings.TrimSuffix(text, "\n"))
			c.submit(u)
		} else {
			c.startTyping(u)
		}
		c.shiftEnter = false
	}
}

// layout draws the composer row: emoji, attach and folder buttons, the input
// and the round send button.
func (c *composerState) layout(gtx layout.Context, u *UI) layout.Dimensions {
	if c.focusPending {
		c.focusPending = false
		if u.modal.kind == modalNone && !u.modal.searchOpen {
			gtx.Execute(key.FocusCmd{Tag: &c.editor.Editor})
		}
	}
	c.handleKeys(gtx, u)
	c.editorEvents(gtx, u)
	if c.emojiBtn.Clickable.Clicked(gtx) {
		c.emojiOpen = !c.emojiOpen
		u.chat.moreOpen = false
	}
	if c.attachBtn.Clickable.Clicked(gtx) {
		u.pickFiles()
	}
	if c.folderBtn.Clickable.Clicked(gtx) {
		u.pickFolder()
	}
	if c.send.Clicked(gtx) {
		c.submit(u)
	}

	return layout.Inset{Top: 8, Bottom: 8, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.End}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return c.emojiBtn.Layout(gtx, u.pal, u.pal.TextMuted) }),
			hgap(6),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return c.attachBtn.Layout(gtx, u.pal, u.pal.TextMuted) }),
			hgap(6),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return c.folderBtn.Layout(gtx, u.pal, u.pal.TextMuted) }),
			hgap(6),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				// The input grows to 120dp and then scrolls, as in the CSS.
				if max := gtx.Dp(120); gtx.Constraints.Max.Y > max {
					gtx.Constraints.Max.Y = max
				}
				gtx.Constraints.Min.Y = gtx.Dp(38)
				dims := c.editor.Layout(gtx, u.pal, u.th, "Type a message")
				if txt := c.editor.Editor.Text(); txt != "" {
					if txt != c.lastText {
						c.lastText = txt
						c.cachedEmoji = findEmojiPositions(txt)
					}
					if len(c.cachedEmoji) > 0 {
						em := gtx.Sp(14)
						cl := clip.Rect(image.Rect(0, 0, dims.Size.X, dims.Size.Y)).Push(gtx.Ops)
						off := op.Offset(image.Pt(gtx.Dp(12), gtx.Dp(9))).Push(gtx.Ops)
						for _, e := range c.cachedEmoji {
							img, ok := emojiImage(e.glyph)
							if !ok {
								continue
							}
							for _, reg := range c.editor.Editor.Regions(e.rune, e.end, nil) {
								b := reg.Bounds
								r := image.Rect(b.Min.X+(b.Dx()-em)/2, b.Max.Y-reg.Baseline-em*4/5, 0, 0)
								r.Max = r.Min.Add(image.Pt(em, em))
								fillRect(gtx, image.Rect(b.Min.X-1, r.Min.Y-1, b.Max.X+1, r.Max.Y+1), u.pal.Input)
								paintSprite(gtx, img, r)
							}
						}
						off.Pop()
						cl.Pop()
					}
				} else if c.lastText != "" {
					c.lastText = ""
					c.cachedEmoji = nil
				}
				return dims
			}),
			hgap(6),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return c.sendButton(gtx, u) }),
		)
	})
}

// sendButton is the 38dp round accent button with the paper plane.
func (c *composerState) sendButton(gtx layout.Context, u *UI) layout.Dimensions {
	bg := u.pal.Accent
	if c.send.Hovered() {
		bg = u.pal.AccentDark
	}
	d := gtx.Dp(38)
	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			fillCircle(gtx, image.Rect(0, 0, d, d), bg)
			return layout.Dimensions{Size: image.Pt(d, d)}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(d, d))
			return c.send.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return theme.IconSend.Layout(gtx, 18, white)
				})
			})
		}),
	)
}

// layoutReplyBar shows the quoted message while replying or editing.
func (c *composerState) layoutReplyBar(gtx layout.Context, u *UI) layout.Dimensions {
	if c.editingMsg == nil && c.replyTo == nil {
		return layout.Dimensions{}
	}
	if c.cancelReply.Clicked(gtx) {
		if c.editingMsg != nil {
			c.editingMsg = nil
			c.editor.Editor.SetText(c.drafts[u.activeID])
		}
		c.replyTo = nil
		return layout.Dimensions{}
	}
	title := "Reply"
	body := ""
	if c.editingMsg != nil {
		title = "Edit message"
		body = c.editingMsg.Body
	} else {
		body = c.replyTo.Body
		if body == "" {
			body = "File"
		}
	}
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			size := gtx.Constraints.Min
			fillRect(gtx, image.Rect(0, 0, size.X, size.Y), u.pal.Header)
			fillRect(gtx, image.Rect(0, 0, gtx.Dp(4), size.Y), u.pal.Accent)
			fillRect(gtx, image.Rect(0, 0, size.X, gtx.Dp(1)), u.pal.Border)
			return layout.Dimensions{Size: size}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: 6, Bottom: 6, Left: 14, Right: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, u.th, title, 11, u.pal.Accent, font.Bold, 1)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, u.th, body, 12, u.pal.TextMuted, font.Normal, 1)
							}),
						)
					}),
					hgap(8),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layoutIconButton(gtx, &c.cancelReply, theme.IconClose, 14, 28, false, u.pal, u.pal.TextMuted)
					}),
				)
			})
		}),
	)
}

// layoutPendingBar lists the staged attachments in a horizontally scrollable strip above the composer.
func (c *composerState) layoutPendingBar(gtx layout.Context, u *UI) layout.Dimensions {
	if len(c.pending) == 0 {
		return layout.Dimensions{}
	}
	if c.clearPending.Clickable.Clicked(gtx) {
		c.pending = nil
		return layout.Dimensions{}
	}
	keep := c.pending[:0]
	for i := range c.pending {
		if !c.pending[i].remove.Clicked(gtx) {
			keep = append(keep, c.pending[i])
		}
	}
	c.pending = keep
	if len(c.pending) == 0 {
		return layout.Dimensions{}
	}
	for i := range c.pending {
		if c.pending[i].preview.Clicked(gtx) {
			att := c.pending[i].att
			if att.Kind == AttachBytes || isImageFile(att.FileName) {
				u.modal.openPendingLightbox(att)
			}
		}
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			size := gtx.Constraints.Min
			fillRect(gtx, image.Rect(0, 0, size.X, size.Y), u.pal.Header)
			fillRect(gtx, image.Rect(0, 0, size.X, gtx.Dp(1)), u.pal.Border)
			return layout.Dimensions{Size: size}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: 8, Bottom: 8, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						c.pendingList.Gap = gtx.Dp(6)
						return c.pendingList.Layout(gtx, len(c.pending), func(gtx layout.Context, i int) layout.Dimensions {
							return c.pendingChip(gtx, u, &c.pending[i])
						})
					}),
					hgap(8),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return c.clearPending.Layout(gtx, u.pal, u.th) }),
				)
			})
		}),
	)
}

func (c *composerState) pendingChip(gtx layout.Context, u *UI, p *pendingItem) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
			fillRRect(gtx, r, 8, u.pal.Panel)
			strokeRRect(gtx, r, 8, 1, u.pal.Border)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 4, Bottom: 4, Left: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				isImg := p.att.Kind == AttachBytes || isImageFile(p.att.FileName)
				body := func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							t := gtx.Dp(44)
							box := image.Rect(0, 0, t, t)
							cl := clip.UniformRRect(box, gtx.Dp(6)).Push(gtx.Ops)
							fillRRect(gtx, box, 6, u.pal.Header)
							if p.att.ThumbOp.Size().X > 0 {
								paintSprite(gtx, p.att.ThumbOp, box)
							} else {
								cgtx := gtx
								cgtx.Constraints = layout.Exact(image.Pt(t, t))
								layout.Center.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
									return theme.IconFile.Layout(gtx, 16, u.pal.TextMuted)
								})
							}
							cl.Pop()
							return layout.Dimensions{Size: image.Pt(t, t)}
						}),
						hgap(6),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Max.X = gtx.Dp(150)
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return label(gtx, u.th, p.att.FileName, 12, u.pal.Text, font.Normal, 1)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return label(gtx, u.th, pendingSize(p.att), 11, u.pal.TextMuted, font.Normal, 1)
								}),
							)
						}),
					)
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !isImg {
							return body(gtx)
						}
						return p.preview.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							d := body(gtx)
							cl := clip.Rect(image.Rect(0, 0, d.Size.X, d.Size.Y)).Push(gtx.Ops)
							pointer.CursorPointer.Add(gtx.Ops)
							cl.Pop()
							return d
						})
					}),
					hgap(4),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						col := u.pal.TextMuted
						if p.remove.Hovered() {
							col = u.pal.Danger
						}
						return layoutIconButton(gtx, &p.remove, theme.IconClose, 12, 22, false, u.pal, col)
					}),
				)
			})
		}),
	)
}

// pendingSize is the cached size line of a staged attachment.
func pendingSize(att PendingAttachment) string {
	if att.SizeText != "" {
		return att.SizeText
	}
	if att.Kind == AttachBytes {
		return formatBytes(int64(len(att.PNGBytes)))
	}
	if st, err := os.Stat(att.Path); err == nil {
		if st.IsDir() {
			return "Folder"
		}
		return formatBytes(st.Size())
	}
	return ""
}

// layoutEmojiPopover floats the emoji grid over the bottom-left of the chat
// pane (8 columns, gap 4, padding 8, 62dp above the pane's bottom edge).
func (c *composerState) layoutEmojiPopover(gtx layout.Context, u *UI, size image.Point) {
	if !c.emojiOpen {
		return
	}
	const cols = 8
	rows := (len(emoji.Supported) + cols - 1) / cols
	btn, gap, pad := gtx.Dp(26), gtx.Dp(4), gtx.Dp(8)
	w := cols*btn + (cols-1)*gap + 2*pad
	h := rows*btn + (rows-1)*gap + 2*pad
	off := op.Offset(image.Pt(gtx.Dp(16), size.Y-gtx.Dp(62)-h)).Push(gtx.Ops)
	cl := clip.Rect(image.Rect(0, 0, w, h)).Push(gtx.Ops)
	event.Op(gtx.Ops, &c.emojiBgTag)
	fillRRect(gtx, image.Rect(0, 0, w, h), 10, u.pal.Panel)
	strokeRRect(gtx, image.Rect(0, 0, w, h), 10, 1, u.pal.Border)
	for i := range emoji.Supported {
		e := emoji.Supported[i]
		x := pad + (i%cols)*(btn+gap)
		y := pad + (i/cols)*(btn+gap)
		o := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		b := &c.emojiBtns[i]
		if b.Clicked(gtx) {
			c.editor.Editor.Insert(e.Glyph)
			c.startTyping(u)
		}
		b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(btn, btn))
			bg := color.NRGBA{}
			if b.Hovered() {
				bg = u.pal.Hover
			}
			return layout.Stack{Alignment: layout.Center}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					fillRRect(gtx, image.Rect(0, 0, btn, btn), 6, bg)
					return layout.Dimensions{Size: image.Pt(btn, btn)}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					return emojiSprite(gtx, u, e.Glyph, 18)
				}),
			)
		})
		o.Pop()
	}
	cl.Pop()
	off.Pop()
}

// layoutDropTarget makes the chat pane accept dropped files and text.
func (c *composerState) layoutDropTarget(gtx layout.Context, u *UI, size image.Point) {
	area := clip.Rect(image.Rect(0, 0, size.X, size.Y)).Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, &c.dropTag)
	pass.Pop()
	area.Pop()
	for _, mime := range dropMimes {
		for {
			ev, ok := gtx.Event(transfer.TargetFilter{Target: &c.dropTag, Type: mime})
			if !ok {
				break
			}
			de, ok := ev.(transfer.DataEvent)
			if !ok {
				continue
			}
			text := readDrop(de)
			if paths := droppedPaths(text, mime); len(paths) > 0 {
				u.comp.addPathsAsync(paths, u.Post)
			} else if text != "" {
				u.comp.editor.Editor.Insert(strings.TrimRight(text, "\r\n"))
			}
		}
	}
}

// readDrop reads a dropped payload and closes it.
func readDrop(de transfer.DataEvent) string {
	if de.Open == nil {
		return ""
	}
	r := de.Open()
	if r == nil {
		return ""
	}
	defer r.Close()
	b, err := readAllCap(r)
	if err != nil {
		return ""
	}
	return string(b)
}

// droppedPaths extracts local file paths from a dropped payload.
func droppedPaths(text, mime string) []string {
	var paths []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p := line
		if strings.HasPrefix(line, "file:") {
			if u, err := url.Parse(line); err == nil {
				p = u.Path
				if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
					p = p[1:]
				}
			}
		}
		if _, err := os.Stat(p); err != nil {
			continue
		}
		paths = append(paths, p)
	}
	return paths
}

// ---------------------------------------------------------------------------
// Platform helpers

// clipReady reports whether the clipboard could be initialised.
var clipReady bool

// ignore discards any number of return values.
func ignore(...any) {}

// InitClipboard prepares the clipboard; call once at startup.
func InitClipboard() { clipReady = clipboard.Init() == nil }

// PickFiles and PickFolder are the native file dialogs handed to the service.
func PickFiles() ([]string, error) {
	return zenity.SelectFileMultiple()
}

func PickFolder() (string, error) {
	return zenity.SelectFile(zenity.Directory())
}

// pickFiles opens the file picker off the UI thread.
func (u *UI) pickFiles() {
	go func() {
		paths, err := PickFiles()
		if err != nil {
			if !errors.Is(err, zenity.ErrCanceled) {
				u.Post("ui:pick-error", err)
			}
			return
		}
		u.Post("ui:picked", paths)
	}()
}

// pickFolder opens the folder picker off the UI thread.
func (u *UI) pickFolder() {
	go func() {
		p, err := PickFolder()
		if err != nil {
			if !errors.Is(err, zenity.ErrCanceled) {
				u.Post("ui:pick-error", err)
			}
			return
		}
		u.Post("ui:picked-folder", p)
	}()
}

// pasteClipboard stages a clipboard image, copied files, or text (Ctrl+V / Win+V).
func (u *UI) pasteClipboard() {
	go func() {
		c, err := readClipboardContent()
		if err != nil {
			u.Post("notify:toast", app.ToastEvent{Kind: "error", Title: "Paste failed", Body: err.Error()})
			return
		}
		switch c.kind {
		case "image":
			name := fmt.Sprintf("screenshot-%d.png", time.Now().UnixMilli())
			att := PendingAttachment{Kind: AttachBytes, FileName: name, PNGBytes: c.pngBytes}
			if t := decodePNG(c.pngBytes); t != nil {
				att.Thumb = t
				att.ThumbOp = paint.NewImageOp(toRGBA(t))
			}
			u.Post("ui:pasted-image", att)
		case "files":
			if len(c.paths) > 0 {
				u.Post("ui:picked", c.paths)
			}
		case "text":
			if c.text != "" {
				u.Post("ui:pasted-text", c.text)
			}
		}
	}()
}

// copyText puts text on the clipboard (message copy and code copy).
func (u *UI) copyText(s string) {
	if !clipReady {
		u.toast("error", "Clipboard", "Clipboard is not available")
		return
	}
	ignore(clipboard.Write(context.Background(), clipboard.FmtText, []byte(s)))
}

// copyImageFile decodes a local image file and places PNG bytes on the clipboard.
func (u *UI) copyImageFile(path string) {
	if !clipReady {
		u.toast("error", "Clipboard", "Clipboard is not available")
		return
	}
	go func() {
		f, err := os.Open(path)
		if err != nil {
			u.Post("ui:pick-error", err)
			return
		}
		defer f.Close()
		img, _, err := image.Decode(f)
		if err != nil {
			u.Post("ui:pick-error", err)
			return
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			u.Post("ui:pick-error", err)
			return
		}
		clipboard.Write(context.Background(), clipboard.FmtImage, buf.Bytes())
		u.Post("notify:toast", app.ToastEvent{Kind: "sent", Title: "Copied", Body: "Image copied to clipboard"})
	}()
}

// copyImage encodes an in-memory image.Image as PNG and puts it on the clipboard.
func (u *UI) copyImage(img image.Image) {
	if !clipReady || img == nil {
		return
	}
	go func() {
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return
		}
		clipboard.Write(context.Background(), clipboard.FmtImage, buf.Bytes())
		u.Post("notify:toast", app.ToastEvent{Kind: "sent", Title: "Copied", Body: "Image copied to clipboard"})
	}()
}
