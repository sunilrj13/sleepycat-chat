package ui

import (
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"lanmsg/internal/app"
	"lanmsg/internal/storage"
	"lanmsg/internal/transfer"
	"lanmsg/internal/ui/emoji"
	"lanmsg/internal/ui/theme"
)

// quickReactions are the emoji offered on a message's hover bar.
var quickReactions = [4]string{"👍", "❤️", "😂", "🔥"}

// darkText is the text colour on the amber "Executable" badge.
var darkText = color.NRGBA{A: 0xff, R: 0x11, G: 0x11, B: 0x11}

// emojiPos locates one emoji sprite inside a bubble's text.
type emojiPos struct {
	rune  int
	end   int
	glyph string
}

// msgWidgets holds the stable widgets of one message row.
type msgWidgets struct {
	sel        widget.Selectable
	text       string
	emojiAt    []emojiPos
	links      []linkSpan
	regions    []widget.Region
	rawBody    string
	isCode     bool
	codeText   string
	hovered    bool
	barHovered bool
	barTag     struct{}

	quick                           [len(quickReactions)]widget.Clickable
	reply, forward, edit, copy, del widget.Clickable
	react                           map[string]*widget.Clickable
	thumb                           widget.Clickable
	show, cancel, copyImg, copyCode Button
}

func newMsgWidgets() *msgWidgets {
	w := &msgWidgets{react: map[string]*widget.Clickable{}}
	w.show = Button{Text: "Show", Style: ButtonChip}
	w.cancel = Button{Text: "Cancel", Style: ButtonChip}
	w.copyImg = Button{Text: "Copy", Style: ButtonChip}
	w.copyCode = Button{Text: "Copy code", Style: ButtonChip}
	return w
}

// chatState is the open conversation: header buttons, the message list and
// the live transfer progress.
type chatState struct {
	messages     []app.MessageView
	list         layout.List
	progress     map[string]transfer.ProgressEvent
	hasMoreOlder bool
	highlightID  string
	hoveredID    string
	hoverStart   time.Time

	hSearch, hPin, hMute, hFolder, hMore IconButton
	headerInfo                           widget.Clickable
	scrollDown                           IconButton
	moreOpen                             bool
	moreMenu                             *Menu

	widgets map[string]*msgWidgets
}

func newChatState() chatState {
	c := chatState{
		progress: map[string]transfer.ProgressEvent{},
		widgets:  map[string]*msgWidgets{},
		moreMenu: newMenu(4),
	}
	c.list.Axis = layout.Vertical
	c.list.ScrollToEnd = true
	c.hSearch = IconButton{Icon: theme.IconSearch, Diameter: 28, IconSize: 16}
	c.hPin = IconButton{Icon: theme.IconPin, Diameter: 28, IconSize: 16}
	c.hMute = IconButton{Icon: theme.IconVolume, Diameter: 28, IconSize: 16}
	c.hFolder = IconButton{Icon: theme.IconFolder, Diameter: 28, IconSize: 16}
	c.hMore = IconButton{Icon: theme.IconMore, Diameter: 28, IconSize: 16}
	c.scrollDown = IconButton{Icon: theme.IconArrowDown, Diameter: 36, IconSize: 18}
	return c
}

// widget returns the stable widget set of a message.
func (c *chatState) widget(id string) *msgWidgets {
	w, ok := c.widgets[id]
	if !ok {
		w = newMsgWidgets()
		c.widgets[id] = w
	}
	return w
}

// pruneWidgets drops the widgets of messages that left the list.
func (c *chatState) pruneWidgets() {
	alive := make(map[string]*msgWidgets, len(c.messages))
	for i := range c.messages {
		if w, ok := c.widgets[c.messages[i].ID]; ok {
			alive[c.messages[i].ID] = w
		}
	}
	c.widgets = alive
}

// hidden frees the timeline while the window is closed to the tray.
func (c *chatState) hidden() {
	c.messages = nil
	c.progress = map[string]transfer.ProgressEvent{}
	c.widgets = map[string]*msgWidgets{}
	c.moreOpen = false
	c.hoveredID = ""
}

// loadFirstPage loads the newest page of the active chat and shows its end,
// or shows highlightID when it is on that page.
func (c *chatState) loadFirstPage(u *UI) {
	page, _ := u.svc.GetMessagesPage(u.activeID, pageSize, 0)
	c.messages = page
	c.hasMoreOlder = len(page) == pageSize
	c.pruneWidgets()
	c.list.Position = layout.Position{}
	if c.highlightID != "" {
		for i := range page {
			if page[i].ID == c.highlightID {
				c.list.Position = layout.Position{First: i, BeforeEnd: true}
				break
			}
		}
	}
}

// append adds a message that just arrived, as the "message:new" handler does.
func (c *chatState) append(u *UI, mv app.MessageView) {
	c.messages = append(c.messages, mv)
	c.widget(mv.ID)
	c.list.Position.BeforeEnd = false
}

// reload re-reads the whole conversation, as the "message:status" handler does.
func (c *chatState) reload(u *UI) {
	msgs, _ := u.svc.GetMessages(u.activeID)
	c.messages = msgs
	c.hasMoreOlder = len(msgs) >= pageSize
	c.pruneWidgets()
}

// updateMessageStatus updates a single message's status in place without
// reloading the conversation from SQLite. Returns true if the message was found.
func (c *chatState) updateMessageStatus(id, status string) bool {
	if id == "" || status == "" {
		return false
	}
	for i := len(c.messages) - 1; i >= 0; i-- {
		if c.messages[i].ID == id {
			c.messages[i].Status = status
			return true
		}
	}
	return false
}

// updateTransferPath updates a single transfer's local path and status in place.
func (c *chatState) updateTransferPath(transferID, localPath string) bool {
	if transferID == "" || localPath == "" {
		return false
	}
	for i := len(c.messages) - 1; i >= 0; i-- {
		tr := c.messages[i].Transfer
		if tr != nil && tr.TransferID == transferID {
			tr.LocalPath = localPath
			tr.Status = "done"
			return true
		}
	}
	return false
}

// ExtractCodeBlock mirrors the web UI's helper: a fenced block yields its
// body; text that looks like code (3+ lines with braces, an error keyword or
// indented lines) is returned whole.
func ExtractCodeBlock(text string) (string, bool) {
	if strings.HasPrefix(text, "```") {
		rest := text[3:]
		i := 0
		for i < len(rest) && isWordByte(rest[i]) {
			i++
		}
		body := rest[i:]
		if strings.HasPrefix(body, "\n") && strings.HasSuffix(body, "```") {
			return strings.TrimRight(body[1:len(body)-3], " \t\r\n"), true
		}
	}
	lines := strings.Split(text, "\n")
	if len(lines) < 3 {
		return "", false
	}
	if strings.Contains(text, "{") || strings.Contains(text, "ERROR") || strings.Contains(text, "Exception") {
		return text, true
	}
	for _, l := range lines {
		if strings.HasPrefix(l, "  ") || strings.HasPrefix(l, "\t") {
			return text, true
		}
	}
	return "", false
}

// isWordByte reports b as a \w character for the fence's language tag.
func isWordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

// reactionCounts tallies reactions per emoji, keeping first-appearance order.
func reactionCounts(rx []storage.Reaction) (order []string, counts []int) {
	index := map[string]int{}
	for _, r := range rx {
		g := emoji.Normalize(r.Emoji)
		if i, ok := index[g]; ok {
			counts[i]++
			continue
		}
		index[g] = len(order)
		order = append(order, g)
		counts = append(counts, 1)
	}
	return order, counts
}

// layoutChatPane draws the conversation column: search panel, header,
// timeline and composer, with the floating popups on top.
func (u *UI) layoutChatPane(gtx layout.Context) layout.Dimensions {
	w, h := gtx.Constraints.Max.X, gtx.Constraints.Max.Y
	fillRect(gtx, image.Rect(0, 0, w, h), u.pal.Chat)
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.modal.layoutSearch(gtx, u) }),
		layout.Flexed(1, u.layoutConversation),
	)
	size := dims.Size
	u.comp.layoutDropTarget(gtx, u, size)
	u.chat.layoutMoreMenu(gtx, u, size)
	u.comp.layoutEmojiPopover(gtx, u, size)
	return dims
}

// layoutConversation shows the empty state or the open chat.
func (u *UI) layoutConversation(gtx layout.Context) layout.Dimensions {
	if _, ok := u.activeItem(); !ok {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					o := paint.PushOpacity(gtx.Ops, 0.72)
					d := paintImageFit(gtx, iconOp, 56)
					o.Pop()
					return d
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: image.Pt(0, gtx.Dp(12))}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, u.th, "Select a chat", 14, u.pal.TextMuted, font.Medium, 1)
				}),
			)
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.chat.layoutHeader(gtx, u) }),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return u.chat.layoutList(gtx, u) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.comp.layoutReplyBar(gtx, u) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.comp.layoutPendingBar(gtx, u) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.comp.layout(gtx, u) }),
	)
}

// chatSubtitle is the second header line, as renderActiveHeader builds it.
func chatSubtitle(u *UI, it app.SidebarItem) string {
	if u.comp.typing[it.ID] {
		return "typing..."
	}
	if it.Kind == "group" {
		return memberCount(it)
	}
	if it.Online {
		parts := make([]string, 0, 2)
		if it.IP != "" {
			parts = append(parts, it.IP)
		}
		if it.StatusText != "" {
			parts = append(parts, it.StatusText)
		}
		s := strings.Join(parts, " · ")
		if s == "" {
			s = "online"
		}
		return s
	}
	if it.LastSeen != 0 {
		return "last seen " + formatTime(it.LastSeen)
	}
	return "offline"
}

// layoutHeader draws the avatar, title, subtitle and the chat actions.
func (c *chatState) layoutHeader(gtx layout.Context, u *UI) layout.Dimensions {
	it, ok := u.activeItem()
	if !ok {
		return layout.Dimensions{}
	}
	if c.hSearch.Clickable.Clicked(gtx) {
		u.openSearch(false)
	}
	if c.hPin.Clickable.Clicked(gtx) {
		u.svc.TogglePin(it.ID, it.Kind)
	}
	if c.hMute.Clickable.Clicked(gtx) {
		u.svc.ToggleMute(it.ID, it.Kind)
	}
	if c.hFolder.Clickable.Clicked(gtx) {
		u.svc.OpenPath("")
	}
	if c.hMore.Clickable.Clicked(gtx) {
		c.moreOpen = !c.moreOpen
		if c.moreOpen {
			u.comp.emojiOpen = false
			u.sb.statusMenu.open = false
		}
	}
	if !it.IsSelf && c.headerInfo.Clicked(gtx) {
		c.moreOpen = false
		if it.Kind == "group" {
			u.modal.openGroupInfo(u)
		} else {
			u.modal.openPeerInfo(u)
		}
	}

	name := it.Name
	if it.IsSelf {
		name += " (You)"
	}
	pinCol := u.pal.TextMuted
	if it.Pinned {
		pinCol = u.pal.Accent
	}
	muteCol := u.pal.TextMuted
	if it.Muted {
		muteCol = u.pal.Danger
	}

	w := gtx.Constraints.Max.X
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			h := gtx.Constraints.Min.Y
			fillRect(gtx, image.Rect(0, 0, w, h), u.pal.Header)
			fillRect(gtx, image.Rect(0, h-gtx.Dp(1), w, h), u.pal.Border)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			gtx.Constraints.Min.Y = gtx.Dp(chatHeaderH)
			return layout.Inset{Top: 10, Bottom: 10, Left: 14, Right: 14}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return c.headerInfo.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									av := Avatar{Name: it.Name, Group: it.Kind == "group", NoDot: true}
									return av.Layout(gtx, u.pal, u.th)
								}),
								hgap(10),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min.Y = 0
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return label(gtx, u.th, name, 15, u.pal.Text, font.Medium, 1)
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return label(gtx, u.th, chatSubtitle(u, it), 12, u.pal.TextMuted, font.Normal, 1)
										}),
									)
								}),
							)
						})
					}),
					hgap(2),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return c.hSearch.Layout(gtx, u.pal, u.pal.TextMuted) }),
					hgap(2),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return c.hPin.Layout(gtx, u.pal, pinCol) }),
					hgap(2),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return c.hMute.Layout(gtx, u.pal, muteCol) }),
					hgap(2),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return c.hFolder.Layout(gtx, u.pal, u.pal.TextMuted) }),
					hgap(2),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return c.hMore.Layout(gtx, u.pal, u.pal.TextMuted) }),
				)
			})
		}),
	)
}

// layoutMoreMenu floats the chat options menu under the header's more button.
func (c *chatState) layoutMoreMenu(gtx layout.Context, u *UI, size image.Point) {
	if !c.moreOpen {
		return
	}
	it, ok := u.activeItem()
	if !ok {
		c.moreOpen = false
		return
	}
	entries := []string{"Export chat (.txt)", "Clear chat"}
	danger := 1
	if it.Kind == "group" {
		entries = []string{"Group info", "Export chat (.txt)", "Clear chat"}
		danger = 2
	} else if it.Kind == "dm" && !it.IsSelf {
		entries = []string{"Peer info", "Set nickname", "Export chat (.txt)", "Clear chat"}
		danger = 3
	}
	off := op.Offset(image.Pt(size.X-gtx.Dp(162), gtx.Dp(52)+u.modal.searchPanelH)).Push(gtx.Ops)
	pick := c.moreMenu.layout(gtx, u, entries, danger)
	off.Pop()
	if pick < 0 {
		return
	}
	c.moreOpen = false
	switch entries[pick] {
	case "Group info":
		u.modal.openGroupInfo(u)
	case "Peer info":
		u.modal.openPeerInfo(u)
	case "Set nickname":
		u.modal.openNickname(u)
	case "Export chat (.txt)":
		path, err := u.svc.ExportChat(u.activeID)
		if err != nil {
			u.toast("error", "Export failed", err.Error())
			return
		}
		u.toast("sent", "Exported", path)
		u.svc.OpenPath(path)
	case "Clear chat":
		u.modal.openClearChat()
	}
}

// formatDatePill formats a message date separator ("Today", "Yesterday", or "02 Jan 2006").
func formatDatePill(ts int64) string {
	if ts == 0 {
		return ""
	}
	t := time.Unix(ts, 0).Local()
	now := time.Now().Local()
	y, m, d := t.Date()
	ny, nm, nd := now.Date()
	if y == ny && m == nm && d == nd {
		return "Today"
	}
	yesterday := now.AddDate(0, 0, -1)
	yy, ym, yd := yesterday.Date()
	if y == yy && m == ym && d == yd {
		return "Yesterday"
	}
	return t.Format("02 Jan 2006")
}

// sameCalendarDay reports whether two unix timestamps fall on the same local date.
func sameCalendarDay(a, b int64) bool {
	if a == 0 || b == 0 {
		return false
	}
	ay, am, ad := time.Unix(a, 0).Local().Date()
	by, bm, bd := time.Unix(b, 0).Local().Date()
	return ay == by && am == bm && ad == bd
}

// layoutList draws the timeline and loads older pages when scrolled to the
// top, like the message-list scroll handler of the web UI.
func (c *chatState) layoutList(gtx layout.Context, u *UI) layout.Dimensions {
	if c.scrollDown.Clickable.Clicked(gtx) {
		c.list.Position = layout.Position{}
		c.list.ScrollToEnd = true
	}
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: chatPadTop, Bottom: chatPadTop, Left: chatPadX, Right: chatPadX}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				pos := c.list.Position
				if u.activeID != "" && c.hasMoreOlder && !u.loadingOlder && pos.BeforeEnd &&
					pos.First == 0 && pos.Offset <= 80 {
					u.loadingOlder = true
					older, _ := u.svc.GetMessagesPage(u.activeID, pageSize, len(c.messages))
					u.loadingOlder = false
					c.hasMoreOlder = len(older) == pageSize
					if len(older) > 0 {
						c.messages = append(older, c.messages...)
						c.list.Position.First += len(older)
						c.list.Position.BeforeEnd = true
					}
				}
				c.list.Gap = gtx.Dp(msgGap)
				firstIdx := c.list.Position.First
				d := c.list.Layout(gtx, len(c.messages), func(gtx layout.Context, i int) layout.Dimensions {
					mv := c.messages[i]
					showDate := i == 0 || !sameCalendarDay(c.messages[i-1].CreatedAt, mv.CreatedAt)
					if !showDate {
						return c.layoutRow(gtx, u, mv, i == firstIdx)
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return c.layoutDateSeparator(gtx, u, mv.CreatedAt)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return c.layoutRow(gtx, u, mv, i == firstIdx)
						}),
					)
				})
				if d.Size.X < gtx.Constraints.Min.X {
					d.Size.X = gtx.Constraints.Min.X
				}
				if d.Size.Y < gtx.Constraints.Min.Y {
					d.Size.Y = gtx.Constraints.Min.Y
				}
				return d
			})
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if !c.list.Position.BeforeEnd || len(c.messages) == 0 {
				return layout.Dimensions{}
			}
			return layout.SE.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: 16, Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Stack{}.Layout(gtx,
						layout.Expanded(func(gtx layout.Context) layout.Dimensions {
							r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
							fillRRect(gtx, r, 18, u.pal.Panel)
							strokeRRect(gtx, r, 18, 1, u.pal.Border)
							return layout.Dimensions{Size: gtx.Constraints.Min}
						}),
						layout.Stacked(func(gtx layout.Context) layout.Dimensions {
							return c.scrollDown.Layout(gtx, u.pal, u.pal.Text)
						}),
					)
				})
			})
		}),
	)
}

func (c *chatState) layoutDateSeparator(gtx layout.Context, u *UI, ts int64) layout.Dimensions {
	txt := formatDatePill(ts)
	if txt == "" {
		return layout.Dimensions{}
	}
	return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Stack{}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
					fillRRect(gtx, r, 10, u.pal.Panel)
					strokeRRect(gtx, r, 10, 1, u.pal.Border)
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 3, Bottom: 3, Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, u.th, txt, 11, u.pal.TextMuted, font.Medium, 1)
					})
				}),
			)
		})
	})
}

// layoutRow draws one message: bubble and reactions, with the hover action bar
// placed beside the bubble (or floating above wide bubbles). Only one row may
// show the bar at a time and row height never changes, avoiding overlap/jitter.
func (c *chatState) layoutRow(gtx layout.Context, u *UI, mv app.MessageView, isTop bool) layout.Dimensions {
	w := c.widget(mv.ID)
	maxW := gtx.Constraints.Max.X * 72 / 100
	if capW := gtx.Dp(480); maxW > capW {
		maxW = capW
	}
	var bubbleSize image.Point
	column := func(gtx layout.Context) layout.Dimensions {
		align := layout.Start
		if mv.IsOutgoing {
			align = layout.End
		}
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max.X = maxW
				d := c.layoutBubble(gtx, u, mv, w)
				bubbleSize = d.Size
				return d
			}),
		}
		if len(mv.Reactions) > 0 && !mv.IsDeleted {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max.X = maxW
				return layout.Inset{Top: 3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return c.layoutReactions(gtx, u, mv, w)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical, Alignment: align}.Layout(gtx, children...)
	}

	row := layout.Rigid(column)
	rest := layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
	})
	var dims layout.Dimensions
	if mv.IsOutgoing {
		dims = layout.Flex{}.Layout(gtx, rest, row)
	} else {
		dims = layout.Flex{}.Layout(gtx, row, rest)
	}

	// Track hover strictly inside this row's own bounds so neighbor rows never
	// fight over pointer events or display two action bars simultaneously.
	area := clip.Rect(image.Rect(0, 0, dims.Size.X, dims.Size.Y)).Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, w)
	pass.Pop()
	area.Pop()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: w, Kinds: pointer.Enter | pointer.Leave})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok {
			if pe.Kind == pointer.Enter {
				w.hovered = true
				if c.hoveredID != mv.ID {
					c.hoveredID = mv.ID
					c.hoverStart = gtx.Now
				}
			} else {
				w.hovered = false
			}
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &w.barTag, Kinds: pointer.Enter | pointer.Leave})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok {
			if pe.Kind == pointer.Enter {
				w.barHovered = true
				c.hoveredID = mv.ID
			} else {
				w.barHovered = false
			}
		}
	}

	barBtnHovered := false
	for i := range w.quick {
		if w.quick[i].Hovered() {
			barBtnHovered = true
		}
	}
	if w.reply.Hovered() || w.forward.Hovered() || w.edit.Hovered() || w.copy.Hovered() || w.del.Hovered() {
		barBtnHovered = true
	}
	if !w.hovered && !w.barHovered && !barBtnHovered && c.hoveredID == mv.ID {
		c.hoveredID = ""
	}

	const hoverActionDelay = 250 * time.Millisecond
	showActions := false
	if c.hoveredID == mv.ID && !mv.IsDeleted {
		if gtx.Now.Sub(c.hoverStart) >= hoverActionDelay || w.barHovered || barBtnHovered {
			showActions = true
		} else {
			gtx.Execute(op.InvalidateCmd{At: c.hoverStart.Add(hoverActionDelay)})
		}
	}

	if showActions {
		cgtx := gtx
		cgtx.Constraints.Min = image.Point{}
		cgtx.Constraints.Max.X = dims.Size.X
		rec := op.Record(gtx.Ops)
		actDims := c.layoutActions(cgtx, u, mv, w)
		call := rec.Stop()
		gap := gtx.Dp(6)
		emptySpace := dims.Size.X - bubbleSize.X - gap
		var x, y int
		var hitRect image.Rectangle
		if emptySpace >= actDims.Size.X {
			// Place beside the bubble so it never covers message text or reactions.
			if mv.IsOutgoing {
				x = dims.Size.X - bubbleSize.X - gap - actDims.Size.X
				hitRect = image.Rect(x, 0, dims.Size.X-bubbleSize.X+gtx.Dp(2), max(bubbleSize.Y, actDims.Size.Y))
			} else {
				x = bubbleSize.X + gap
				hitRect = image.Rect(bubbleSize.X-gtx.Dp(2), 0, x+actDims.Size.X, max(bubbleSize.Y, actDims.Size.Y))
			}
			y = (bubbleSize.Y - actDims.Size.Y) / 2
			if y < 0 {
				y = 0
			}
		} else {
			// Fallback for wide bubbles: flush above the bubble (no dead gap).
			if mv.IsOutgoing {
				x = dims.Size.X - actDims.Size.X
			}
			if x < 0 {
				x = 0
			}
			y = -actDims.Size.Y
			if isTop {
				y = 0
			}
			hitRect = image.Rect(x, y, x+actDims.Size.X, y+actDims.Size.Y+gtx.Dp(4))
		}
		off := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()

		// PassOp on top lets clicks reach the buttons while keeping barHovered
		// true seamlessly across the whole action bar and the gap to the bubble.
		barArea := clip.Rect(hitRect).Push(gtx.Ops)
		barPass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &w.barTag)
		barPass.Pop()
		barArea.Pop()
	} else {
		w.barHovered = false
	}
	return dims
}

// layoutActions is the hover bar: quick reactions, reply, forward, copy, delete.
func (c *chatState) layoutActions(gtx layout.Context, u *UI, mv app.MessageView, w *msgWidgets) layout.Dimensions {
	for i := range quickReactions {
		if w.quick[i].Clicked(gtx) {
			u.svc.ReactToMessage(u.activeID, mv.ID, quickReactions[i])
		}
	}
	if w.reply.Clicked(gtx) {
		r := mv
		u.comp.replyTo = &r
		u.comp.emojiOpen = false
	}
	if w.forward.Clicked(gtx) {
		u.modal.openForward(mv.ID)
	}
	if w.edit.Clicked(gtx) {
		r := mv
		u.comp.editingMsg = &r
		u.comp.replyTo = nil
		u.comp.emojiOpen = false
		u.comp.editor.Editor.SetText(mv.Body)
		n := len([]rune(mv.Body))
		u.comp.editor.Editor.SetCaret(n, n)
	}
	hasImage := mv.Transfer != nil && mv.Transfer.LocalPath != "" && isImageFile(mv.Transfer.FileName)
	hasCopy := mv.Body != "" || hasImage
	if w.copy.Clicked(gtx) {
		if hasImage && mv.Body == "" {
			u.copyImageFile(mv.Transfer.LocalPath)
		} else if mv.Body != "" {
			u.copyText(mv.Body)
			u.toast("sent", "Copied", "Copied to clipboard")
		}
	}
	if w.del.Clicked(gtx) {
		u.modal.openDelete(mv)
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
			fillRRect(gtx, r, 8, u.pal.Panel)
			strokeRRect(gtx, r, 8, 1, u.pal.Border)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 2, Bottom: 2, Left: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				children := make([]layout.FlexChild, 0, len(quickReactions)*2+12)
				for i := range quickReactions {
					if i > 0 {
						children = append(children, hgap(1))
					}
					g := quickReactions[i]
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return actButton(gtx, u, &w.quick[i], func(gtx layout.Context) layout.Dimensions {
							return emojiSprite(gtx, u, g, 13)
						})
					}))
				}
				type actionIcon struct {
					c    *widget.Clickable
					icon *theme.Icon
				}
				icons := []actionIcon{
					{&w.reply, theme.IconReply},
					{&w.forward, theme.IconForward},
				}
				if mv.IsOutgoing && !mv.IsDeleted && mv.TransferID == "" {
					icons = append(icons, actionIcon{&w.edit, theme.IconEdit})
				}
				if hasCopy {
					icons = append(icons, actionIcon{&w.copy, theme.IconCopy})
				}
				icons = append(icons, actionIcon{&w.del, theme.IconTrash})
				for _, ic := range icons {
					children = append(children, hgap(1), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return actButton(gtx, u, ic.c, func(gtx layout.Context) layout.Dimensions {
							return ic.icon.Layout(gtx, 12, u.pal.TextMuted)
						})
					}))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
			})
		}),
	)
}

// actButton is one entry of the hover bar: a 4dp-rounded hover background
// around 3x3dp padding.
func actButton(gtx layout.Context, u *UI, c *widget.Clickable, content func(gtx layout.Context) layout.Dimensions) layout.Dimensions {
	return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				bg := color.NRGBA{}
				if c.Hovered() {
					bg = u.pal.Hover
				}
				fillRRect(gtx, image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y), 4, bg)
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 3, Bottom: 3, Left: 3, Right: 3}.Layout(gtx, content)
			}),
		)
	})
}
