package ui

import (
	"bytes"
	"image"
	"image/color"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/ncruces/zenity"

	"lanmsg/internal/app"
	"lanmsg/internal/notify"
	"lanmsg/internal/storage"
	"lanmsg/internal/ui/theme"
)

type modalKind int

const (
	modalNone modalKind = iota
	modalAddIP
	modalGroup
	modalGroupInfo
	modalPeerInfo
	modalClearChat
	modalBroadcast
	modalForward
	modalDelete
	modalNickname
	modalSettings
	modalLightbox
)

type checkRow struct {
	Bool widget.Bool
	Text string
}

// modalState holds the dialogs, the message search panel and the lightbox.
type modalState struct {
	kind     modalKind
	backdrop widget.Clickable
	cardTag  struct{}

	addIP       TextField
	groupName   TextField
	groupEditID string
	leaveGroup  Button
	peerInfoID  string
	removePeer  Button
	resetFP     Button
	clearConfirm Button
	checkRows   map[string]*checkRow
	checkList   layout.List
	bcastMsg    TextField
	bcastChip   [2]Button // Online, All

	forwardMsgID                    string
	deleteTarget                    *app.MessageView
	delForMe, delForEveryone        Button
	nickname                        TextField
	cancel, primary                 Button
	settingsList                    layout.List
	setName, setStatus, setMaxMB    TextField
	setDir                          TextField
	setSoundPath                    TextField
	browseSound, testSound          Button
	themeMenu                       *Menu
	themeBtn                        Button
	themeOpen                       bool
	themeY                          int
	dlgOrigin                       image.Point
	launch, receipts, sound, onRead Checkbox
	browseDir                       Button

	searchOpen   bool
	searchFocus  bool
	searchDirty  bool
	searchDue    time.Time
	searchAll    Checkbox
	searchInput  TextField
	searchClose  IconButton
	searchHits   []storage.Message
	hitList      layout.List
	searchRows   map[string]*widget.Clickable
	searchPanelH int

	lightboxKey       string
	lightboxPath      string
	lightboxName      string
	lightboxPending   []byte
	lightboxScale     float32 // <= 0 means Fit to viewport
	lightboxPan       f32.Point
	lightboxDragging  bool
	lightboxDragMoved bool
	lightboxDragStart f32.Point
	lightboxDragLast  f32.Point
	lightboxOutPress  bool
	lightboxLastClick time.Time
	lightboxLastPos   f32.Point
	lightboxImgRect   image.Rectangle
	lightboxOp        paint.ImageOp
	lightboxImg       image.Image
	lightboxVpTag     struct{}
	lightboxHeaderTag struct{}
	lightboxClose     IconButton
	lightboxZoomOut   Button
	lightboxZoomPct   Button
	lightboxZoomIn    Button
	lightboxFitBtn    Button
	lightboxCopyBtn   Button
	lightboxSaveBtn   Button
	lightboxOpenBtn   Button
	lightboxPrev      IconButton
	lightboxNext      IconButton
}

func newModalState() modalState {
	m := modalState{
		checkRows:  map[string]*checkRow{},
		searchRows: map[string]*widget.Clickable{},
		themeMenu:  newMenu(3),
	}
	m.cancel = Button{Text: "Cancel", Style: ButtonSecondary}
	m.primary = Button{Text: "OK", Style: ButtonPrimary}
	m.clearConfirm = Button{Text: "Clear chat", Style: ButtonDanger}
	m.leaveGroup = Button{Text: "Leave group", Style: ButtonDanger}
	m.removePeer = Button{Text: "Remove peer", Style: ButtonDanger}
	m.resetFP = Button{Text: "Reset fingerprint", Style: ButtonSecondary}
	m.bcastChip = [2]Button{{Text: "Online", Style: ButtonChip}, {Text: "All", Style: ButtonChip}}
	m.delForMe = Button{Text: "Delete for me", Style: ButtonDanger}
	m.delForEveryone = Button{Text: "Delete for everyone", Style: ButtonDanger}
	m.themeBtn = Button{Style: ButtonSecondary}
	m.browseDir = Button{Text: "Browse", Style: ButtonSecondary}
	m.browseSound = Button{Text: "Browse", Style: ButtonSecondary}
	m.testSound = Button{Text: "Test", Style: ButtonSecondary}
	m.launch.Text = "Start Sleepy Cat Chat on login"
	m.receipts.Text = "Read receipts"
	m.sound.Text = "Notification sound"
	m.onRead.Text = "Notify when opened"
	m.searchAll.Text = "All chats"
	m.searchInput.Style = FieldBare
	m.searchClose = IconButton{Icon: theme.IconClose, Diameter: 28, IconSize: 14}
	m.lightboxClose = IconButton{Icon: theme.IconClose, Diameter: 32, IconSize: 16}
	m.lightboxZoomOut = Button{Text: "-", Style: ButtonChip}
	m.lightboxZoomPct = Button{Text: "100%", Style: ButtonChip}
	m.lightboxZoomIn = Button{Text: "+", Style: ButtonChip}
	m.lightboxFitBtn = Button{Text: "Fit", Style: ButtonChip}
	m.lightboxCopyBtn = Button{Text: "Copy", Style: ButtonSecondary}
	m.lightboxSaveBtn = Button{Text: "Save", Style: ButtonSecondary}
	m.lightboxOpenBtn = Button{Text: "Open", Style: ButtonSecondary}
	m.lightboxPrev = IconButton{Icon: theme.IconChevronLeft, Diameter: 36, IconSize: 18}
	m.lightboxNext = IconButton{Icon: theme.IconChevronRight, Diameter: 36, IconSize: 18}
	m.settingsList.Axis = layout.Vertical
	m.setMaxMB.Editor.Filter = "0123456789"
	m.hitList.Axis = layout.Vertical
	return m
}

// vstack lays children out top-down with a fixed gap, tracking each y.
type vstack struct{ gap, y int }

func (s *vstack) push(gtx layout.Context, w layout.Widget) layout.Dimensions {
	if s.y > 0 {
		s.y += s.gap
	}
	off := op.Offset(image.Pt(0, s.y)).Push(gtx.Ops)
	d := w(gtx)
	off.Pop()
	s.y += d.Size.Y
	return d
}

// field is a labelled dialog input.
func (m *modalState) field(gtx layout.Context, u *UI, title string, f *TextField, hint string) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, u.th, title, 13, u.pal.Text, font.Normal, 1)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return f.Layout(gtx, u.pal, u.th, hint)
			})
		}),
	)
}

// dialog paints a centred modal card (width min(420dp, 92%), radius 12,
// 18dp padding, 12dp gaps) with title, body and the action row.
func (m *modalState) dialog(gtx layout.Context, u *UI, win image.Point, title string, body func(gtx layout.Context, st *vstack) layout.Dimensions, actions ...*Button) layout.Dimensions {
	pad, padPx := unit.Dp(14), gtx.Dp(14)
	dw := gtx.Dp(420)
	if max := win.X * 92 / 100; dw > max {
		dw = max
	}
	c := gtx
	c.Constraints.Min = image.Pt(dw, 0)
	c.Constraints.Max = image.Pt(dw, win.Y-2*padPx)
	rec := op.Record(gtx.Ops)
	dims := layout.Inset{Top: pad, Bottom: pad, Left: pad, Right: pad}.Layout(c, func(gtx layout.Context) layout.Dimensions {
		st := &vstack{gap: gtx.Dp(8)}
		st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, u.th, title, 18, u.pal.Text, font.SemiBold, 1)
		})
		st.push(gtx, func(gtx layout.Context) layout.Dimensions { return body(gtx, st) })
		if len(actions) > 0 {
			st.y += gtx.Dp(4) // the actions row sits 4dp lower
			st.push(gtx, func(gtx layout.Context) layout.Dimensions {
				children := []layout.FlexChild{layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
				})}
				for i, b := range actions {
					if i > 0 {
						children = append(children, hgap(8))
					}
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return b.Layout(gtx, u.pal, u.th)
					}))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
			})
		}
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, st.y)}
	})
	call := rec.Stop()
	size := dims.Size
	origin := image.Pt((win.X-size.X)/2, (win.Y-size.Y)/2)
	m.dlgOrigin = origin
	off := op.Offset(origin).Push(gtx.Ops)
	cl := clip.Rect(image.Rect(0, 0, size.X, size.Y)).Push(gtx.Ops)
	// Absorb pointer events inside the modal card so clicks on labels or empty
	// padding never fall through to m.backdrop and dismiss the dialog.
	event.Op(gtx.Ops, &m.cardTag)
	fillRRect(gtx, image.Rect(0, 0, size.X, size.Y), 12, u.pal.Panel)
	strokeRRect(gtx, image.Rect(0, 0, size.X, size.Y), 12, 1, u.pal.Border)
	call.Add(gtx.Ops)
	cl.Pop()
	off.Pop()
	return layout.Dimensions{Size: size}
}

// checklist draws the scrollable member list (max 160dp).
func (m *modalState) checklist(gtx layout.Context, u *UI, includeGroups bool) layout.Dimensions {
	rows := m.checkRowsFor(u, includeGroups)
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
			fillRRect(gtx, r, 8, u.pal.Panel)
			strokeRRect(gtx, r, 8, 1, u.pal.Border)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: 6, Bottom: 6, Left: 6, Right: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if max := gtx.Dp(160); gtx.Constraints.Max.Y > max {
					gtx.Constraints.Max.Y = gtx.Dp(160)
				}
				return m.checkList.Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
					row := rows[i]
					return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layoutCheckbox(gtx, &row.Bool, row.Text, u.pal, u.th)
					})
				})
			})
		}),
	)
}

// checkRowsFor returns the selectable chats in sidebar order.
func (m *modalState) checkRowsFor(u *UI, includeGroups bool) []*checkRow {
	var rows []*checkRow
	for _, it := range u.items {
		if it.IsSelf || it.Kind == "group" && !includeGroups {
			continue
		}
		r, ok := m.checkRows[it.ID]
		if !ok {
			r = &checkRow{Text: it.Name}
			m.checkRows[it.ID] = r
		}
		r.Text = it.Name
		rows = append(rows, r)
	}
	return rows
}

// checkedIDs returns the ticked chats.
func (m *modalState) checkedIDs(u *UI, includeGroups bool) []string {
	var ids []string
	for _, it := range u.items {
		if it.IsSelf || it.Kind == "group" && !includeGroups {
			continue
		}
		if r, ok := m.checkRows[it.ID]; ok && r.Bool.Value {
			ids = append(ids, it.ID)
		}
	}
	return ids
}

// resetChecks clears every tick.
func (m *modalState) resetChecks() {
	for _, r := range m.checkRows {
		r.Bool.Value = false
	}
}

// ---------------------------------------------------------------------------
// Openers

func (m *modalState) openAddIP(u *UI) {
	m.kind = modalAddIP
	m.primary.Text = "Connect"
	m.addIP.Editor.SetText("")
}

func (m *modalState) openGroup(u *UI) {
	m.kind = modalGroup
	m.primary.Text = "Create"
	m.groupName.Editor.SetText("")
	m.resetChecks()
}

func (m *modalState) openBroadcast(u *UI) {
	m.kind = modalBroadcast
	m.primary.Text = "Send"
	m.bcastMsg.Editor.SetText("")
	m.resetChecks()
}

func (m *modalState) openForward(msgID string) {
	m.kind = modalForward
	m.forwardMsgID = msgID
	m.primary.Text = "Forward"
	m.resetChecks()
}

func (m *modalState) openDelete(mv app.MessageView) {
	m.kind = modalDelete
	mv2 := mv
	m.deleteTarget = &mv2
}

func (m *modalState) openNickname(u *UI) {
	m.kind = modalNickname
	m.primary.Text = "Save"
	name := ""
	if it, ok := u.activeItem(); ok {
		name = it.CustomName
	}
	m.nickname.Editor.SetText(name)
}

func (m *modalState) openSettings(u *UI) {
	m.kind = modalSettings
	m.primary.Text = "Save"
	m.themeOpen = false
	s := u.settings
	m.setName.Editor.SetText(s.DisplayName)
	m.setStatus.Editor.SetText(s.StatusText)
	m.setDir.Editor.SetText(s.DownloadDir)
	m.setSoundPath.Editor.SetText(s.NotifySoundPath)
	m.setMaxMB.Editor.SetText(strconv.Itoa(s.MaxAutoDownloadMB))
	m.launch.Bool.Value = s.LaunchAtLogin
	m.receipts.Bool.Value = s.ReadReceipts
	m.sound.Bool.Value = s.NotifySound
	m.onRead.Bool.Value = s.NotifyOnRead
}

func (m *modalState) resetLightboxView() {
	m.lightboxScale = 0
	m.lightboxPan = f32.Point{}
	m.lightboxDragging = false
	m.lightboxDragMoved = false
	m.lightboxOutPress = false
	m.lightboxImgRect = image.Rectangle{}
	m.lightboxOp = paint.ImageOp{}
	m.lightboxImg = nil
}

func (m *modalState) openLightbox(key string) {
	m.kind = modalLightbox
	m.lightboxKey = key
	m.lightboxPath = ""
	m.lightboxName = ""
	m.lightboxPending = nil
	m.resetLightboxView()
}

func (m *modalState) openPendingLightbox(att PendingAttachment) {
	m.kind = modalLightbox
	m.lightboxKey = ""
	m.lightboxPath = att.Path
	m.lightboxName = att.FileName
	m.lightboxPending = att.PNGBytes
	m.resetLightboxView()
}

func (m *modalState) openGroupInfo(u *UI) {
	it, ok := u.activeItem()
	if !ok || it.Kind != "group" {
		return
	}
	m.kind = modalGroupInfo
	m.groupEditID = it.ID
	m.primary.Text = "Save"
	m.groupName.Editor.SetText(it.Name)
	m.resetChecks()
	for _, id := range it.MemberIDs {
		if r, ok := m.checkRows[id]; ok {
			r.Bool.Value = true
		} else {
			m.checkRows[id] = &checkRow{Text: id}
			m.checkRows[id].Bool.Value = true
		}
	}
}

func (m *modalState) openPeerInfo(u *UI) {
	it, ok := u.activeItem()
	if !ok || it.Kind != "dm" || it.IsSelf {
		return
	}
	m.kind = modalPeerInfo
	m.peerInfoID = it.ID
}

func (m *modalState) openClearChat() {
	m.kind = modalClearChat
}

// openSearch shows the message search panel above the conversation.
func (m *modalState) openSearch(u *UI, allChats bool) {
	m.searchOpen = true
	m.searchFocus = true
	m.searchAll.Bool.Value = allChats
	m.searchInput.Editor.SetText("")
	m.searchHits = nil
}

// dismissTopmost closes the topmost transient layer (Esc / click outside).
func (m *modalState) dismissTopmost(u *UI) {
	switch {
	case m.themeOpen:
		m.themeOpen = false
	case m.kind != modalNone:
		m.kind = modalNone
	case m.searchOpen:
		m.searchOpen = false
	case u.comp.emojiOpen:
		u.comp.emojiOpen = false
	case u.chat.moreOpen:
		u.chat.moreOpen = false
	case u.sb.statusMenu.open:
		u.sb.statusMenu.open = false
	}
}

// ---------------------------------------------------------------------------
// Layout

// layout draws the search panel, the open dialog and the lightbox over the
// window. A full-window backdrop closes them when clicked.
func (m *modalState) layout(gtx layout.Context, u *UI, win image.Point) {
	if m.kind != modalNone && m.kind != modalLightbox {
		m.backdrop.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(win)
			return layout.Dimensions{Size: win}
		})
		if m.backdrop.Clicked(gtx) {
			m.dismissTopmost(u)
			return
		}
	}
	switch m.kind {
	case modalAddIP:
		m.layoutAddIP(gtx, u, win)
	case modalGroup:
		m.layoutGroup(gtx, u, win)
	case modalGroupInfo:
		m.layoutGroupInfo(gtx, u, win)
	case modalPeerInfo:
		m.layoutPeerInfo(gtx, u, win)
	case modalClearChat:
		m.layoutClearChat(gtx, u, win)
	case modalBroadcast:
		m.layoutBroadcast(gtx, u, win)
	case modalForward:
		m.layoutForward(gtx, u, win)
	case modalDelete:
		m.layoutDelete(gtx, u, win)
	case modalNickname:
		m.layoutNickname(gtx, u, win)
	case modalSettings:
		m.layoutSettings(gtx, u, win)
	case modalLightbox:
		m.layoutLightbox(gtx, u, win)
	}
}

func (m *modalState) layoutAddIP(gtx layout.Context, u *UI, win image.Point) layout.Dimensions {
	if m.cancel.Clickable.Clicked(gtx) {
		m.kind = modalNone
	}
	connect := func() {
		ip := strings.TrimSpace(m.addIP.Editor.Text())
		if ip == "" {
			return
		}
		peer, err := u.svc.AddPeerByIP(ip, 24261)
		if err != nil {
			u.toast("error", "Connect failed", err.Error())
			return
		}
		m.kind = modalNone
		u.selectChat(peer.PeerID, "")
	}
	if m.primary.Clickable.Clicked(gtx) {
		connect()
	}
	for {
		ev, ok := m.addIP.Editor.Update(gtx)
		if !ok {
			break
		}
		if _, is := ev.(widget.SubmitEvent); is {
			connect()
		}
	}
	return m.dialog(gtx, u, win, "Add peer by IP", func(gtx layout.Context, st *vstack) layout.Dimensions {
		return st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return m.field(gtx, u, "IP address", &m.addIP, "192.168.1.42")
		})
	}, &m.cancel, &m.primary)
}

func (m *modalState) layoutGroup(gtx layout.Context, u *UI, win image.Point) layout.Dimensions {
	if m.cancel.Clickable.Clicked(gtx) {
		m.kind = modalNone
	}
	if m.primary.Clickable.Clicked(gtx) {
		name := strings.TrimSpace(m.groupName.Editor.Text())
		if ids := m.checkedIDs(u, false); name != "" && len(ids) > 0 {
			g, err := u.svc.CreateGroup(name, ids)
			if err != nil {
				u.toast("error", "Group", err.Error())
			} else {
				m.kind = modalNone
				u.selectChat(g.GroupID, "")
			}
		}
	}
	return m.dialog(gtx, u, win, "New group", func(gtx layout.Context, st *vstack) layout.Dimensions {
		st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return m.field(gtx, u, "Group name", &m.groupName, "Team")
		})
		return st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, u.th, "Members", 13, u.pal.Text, font.Normal, 1)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.checklist(gtx, u, false)
					})
				}),
			)
		})
	}, &m.cancel, &m.primary)
}

func (m *modalState) layoutBroadcast(gtx layout.Context, u *UI, win image.Point) layout.Dimensions {
	if m.cancel.Clickable.Clicked(gtx) {
		m.kind = modalNone
	}
	for i := range m.bcastChip {
		if m.bcastChip[i].Clickable.Clicked(gtx) {
			for _, it := range u.items {
				if r, ok := m.checkRows[it.ID]; ok {
					r.Bool.Value = i == 1 || it.Online
				}
			}
		}
	}
	m.primary.Disabled = len(m.checkedIDs(u, false)) == 0 || strings.TrimSpace(m.bcastMsg.Editor.Text()) == ""
	if m.primary.Clickable.Clicked(gtx) && !m.primary.Disabled {
		u.svc.SendBroadcast(m.checkedIDs(u, false), strings.TrimSpace(m.bcastMsg.Editor.Text()), nil)
		m.kind = modalNone
	}
	return m.dialog(gtx, u, win, "Broadcast", func(gtx layout.Context, st *vstack) layout.Dimensions {
		st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, u.th, "Recipients", 13, u.pal.Text, font.Normal, 1)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.bcastChip[0].Layout(gtx, u.pal, u.th) }),
				hgap(6),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.bcastChip[1].Layout(gtx, u.pal, u.th) }),
			)
		})
		st.push(gtx, func(gtx layout.Context) layout.Dimensions { return m.checklist(gtx, u, false) })
		return st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return m.field(gtx, u, "Message", &m.bcastMsg, "Message")
		})
	}, &m.cancel, &m.primary)
}

func (m *modalState) layoutForward(gtx layout.Context, u *UI, win image.Point) layout.Dimensions {
	if m.cancel.Clickable.Clicked(gtx) {
		m.kind = modalNone
	}
	m.primary.Disabled = len(m.checkedIDs(u, true)) == 0
	if m.primary.Clickable.Clicked(gtx) && !m.primary.Disabled {
		u.svc.ForwardMessage(m.forwardMsgID, m.checkedIDs(u, true))
		m.kind = modalNone
	}
	return m.dialog(gtx, u, win, "Forward message", func(gtx layout.Context, st *vstack) layout.Dimensions {
		st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, u.th, "Select chats", 13, u.pal.Text, font.Normal, 1)
		})
		return st.push(gtx, func(gtx layout.Context) layout.Dimensions { return m.checklist(gtx, u, true) })
	}, &m.cancel, &m.primary)
}

func (m *modalState) layoutDelete(gtx layout.Context, u *UI, win image.Point) layout.Dimensions {
	t := m.deleteTarget
	if t == nil {
		m.kind = modalNone
		return layout.Dimensions{}
	}
	if m.cancel.Clickable.Clicked(gtx) {
		m.kind = modalNone
	}
	if m.delForMe.Clickable.Clicked(gtx) {
		u.svc.DeleteMessage(u.activeID, t.ID, false)
		m.kind = modalNone
	}
	if m.delForEveryone.Clickable.Clicked(gtx) {
		u.svc.DeleteMessage(u.activeID, t.ID, true)
		m.kind = modalNone
	}
	var actions []*Button
	if t.IsOutgoing {
		actions = []*Button{&m.cancel, &m.delForMe, &m.delForEveryone}
	} else {
		actions = []*Button{&m.cancel, &m.delForMe}
	}
	return m.dialog(gtx, u, win, "Delete message", func(gtx layout.Context, st *vstack) layout.Dimensions {
		return st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, u.th, "Delete this message?", 14, u.pal.Text, font.Normal, 0)
		})
	}, actions...)
}

func (m *modalState) layoutNickname(gtx layout.Context, u *UI, win image.Point) layout.Dimensions {
	if m.cancel.Clickable.Clicked(gtx) {
		m.kind = modalNone
	}
	if m.primary.Clickable.Clicked(gtx) {
		u.svc.SetPeerNickname(u.activeID, strings.TrimSpace(m.nickname.Editor.Text()))
		m.kind = modalNone
	}
	return m.dialog(gtx, u, win, "Set nickname", func(gtx layout.Context, st *vstack) layout.Dimensions {
		return st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return m.field(gtx, u, "Local display name (leave empty to reset)", &m.nickname, "Nickname")
		})
	}, &m.cancel, &m.primary)
}

var themeNames = []string{"system", "light", "dark"}

func (m *modalState) layoutSettings(gtx layout.Context, u *UI, win image.Point) layout.Dimensions {
	if m.cancel.Clickable.Clicked(gtx) {
		m.kind = modalNone
	}
	if m.primary.Clickable.Clicked(gtx) {
		s := u.settings
		s.DisplayName = strings.TrimSpace(m.setName.Editor.Text())
		s.StatusText = strings.TrimSpace(m.setStatus.Editor.Text())
		s.DownloadDir = strings.TrimSpace(m.setDir.Editor.Text())
		s.NotifySoundPath = strings.TrimSpace(m.setSoundPath.Editor.Text())
		s.MaxAutoDownloadMB, _ = strconv.Atoi(strings.TrimSpace(m.setMaxMB.Editor.Text()))
		s.LaunchAtLogin = m.launch.Bool.Value
		s.ReadReceipts = m.receipts.Bool.Value
		s.NotifySound = m.sound.Bool.Value
		s.NotifyOnRead = m.onRead.Bool.Value
		if err := u.svc.UpdateSettings(s); err != nil {
			u.toast("error", "Settings", err.Error())
		} else {
			u.settings = u.svc.GetSettings()
			u.self.DisplayName = s.DisplayName
			u.applyTheme()
			m.kind = modalNone
			u.toast("sent", "Saved", "Settings updated")
		}
	}
	if m.themeBtn.Clickable.Clicked(gtx) {
		m.themeOpen = !m.themeOpen
	}
	if m.browseDir.Clickable.Clicked(gtx) {
		go func() {
			p, err := PickFolder()
			if err == nil && p != "" {
				u.Post("ui:dir", p)
			}
		}()
	}
	if m.browseSound.Clickable.Clicked(gtx) {
		go func() {
			filter := zenity.FileFilter{Name: "WAV audio (*.wav)", Patterns: []string{"*.wav"}}
			title := "Select notification sound (.wav)"
			if runtime.GOOS == "darwin" {
				filter = zenity.FileFilter{Name: "Audio files", Patterns: []string{"*.wav", "*.mp3", "*.m4a", "*.aiff", "*.caf"}}
				title = "Select notification sound"
			}
			p, err := zenity.SelectFile(
				zenity.Title(title),
				zenity.FileFilters{filter},
			)
			if err == nil && p != "" {
				u.Post("ui:sound-path", p)
			}
		}()
	}
	if m.testSound.Clickable.Clicked(gtx) {
		p := strings.TrimSpace(m.setSoundPath.Editor.Text())
		go notify.TestSound(p)
	}
	t := u.settings.Theme
	if t == "" {
		t = "system"
	}
	m.themeBtn.Text = strings.ToUpper(t[:1]) + t[1:]

	dims := m.dialog(gtx, u, win, "Settings", func(gtx layout.Context, st *vstack) layout.Dimensions {
		maxListH := win.Y - gtx.Dp(140)
		if maxListH < gtx.Dp(180) {
			maxListH = gtx.Dp(180)
		}
		lgtx := gtx
		lgtx.Constraints.Max.Y = maxListH
		lgtx.Constraints.Min.Y = 0

		rows := []layout.Widget{
			func(gtx layout.Context) layout.Dimensions {
				return m.field(gtx, u, "Display name", &m.setName, "Your name")
			},
			func(gtx layout.Context) layout.Dimensions {
				return m.field(gtx, u, "Status", &m.setStatus, "Available")
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, u.th, "Theme", 13, u.pal.Text, font.Normal, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							w := gtx.Dp(150)
							h := gtx.Dp(34)
							btn := m.themeBtn.Clickable.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Stack{}.Layout(gtx,
									layout.Expanded(func(gtx layout.Context) layout.Dimensions {
										r := image.Rect(0, 0, w, h)
										fillRRect(gtx, r, 8, u.pal.Input)
										strokeRRect(gtx, r, 8, 1, u.pal.Border)
										return layout.Dimensions{Size: image.Pt(w, h)}
									}),
									layout.Stacked(func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints = layout.Exact(image.Pt(w, h))
										return layout.Inset{Left: 12, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
												layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
													return label(gtx, u.th, m.themeBtn.Text, 13, u.pal.Text, font.Normal, 1)
												}),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													return label(gtx, u.th, "▾", 11, u.pal.TextMuted, font.Normal, 1)
												}),
											)
										})
									}),
								)
							})
							if !m.themeOpen {
								return btn
							}
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions { return btn }),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Top: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										mw := gtx.Dp(150)
										mh := m.themeMenu.height(gtx, u)
										pick := m.themeMenu.layout(gtx, u, []string{"System", "Light", "Dark"}, -1)
										if pick >= 0 {
											u.settings.Theme = themeNames[pick]
											m.themeOpen = false
										}
										return layout.Dimensions{Size: image.Pt(mw, mh)}
									})
								}),
							)
						})
					}),
				)
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, u.th, "Downloads folder", 13, u.pal.Text, font.Normal, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return m.setDir.Layout(gtx, u.pal, u.th, "")
								}),
								hgap(8),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.browseDir.Layout(gtx, u.pal, u.th) }),
							)
						})
					}),
				)
			},
			func(gtx layout.Context) layout.Dimensions {
				return m.field(gtx, u, "Max auto-download (MB, 0 = unlimited)", &m.setMaxMB, "0")
			},
			func(gtx layout.Context) layout.Dimensions { return m.launch.Layout(gtx, u.pal, u.th) },
			func(gtx layout.Context) layout.Dimensions { return m.receipts.Layout(gtx, u.pal, u.th) },
			func(gtx layout.Context) layout.Dimensions { return m.sound.Layout(gtx, u.pal, u.th) },
			func(gtx layout.Context) layout.Dimensions { return m.onRead.Layout(gtx, u.pal, u.th) },
			func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						soundLbl := "Custom notification sound (.wav, optional)"
						if runtime.GOOS == "darwin" {
							soundLbl = "Custom notification sound (optional)"
						}
						return label(gtx, u.th, soundLbl, 13, u.pal.Text, font.Normal, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return m.setSoundPath.Layout(gtx, u.pal, u.th, "Default system sound")
								}),
								hgap(6),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.browseSound.Layout(gtx, u.pal, u.th) }),
								hgap(6),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.testSound.Layout(gtx, u.pal, u.th) }),
							)
						})
					}),
				)
			},
		}
		return st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return m.settingsList.Layout(lgtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
				bottom := unit.Dp(8)
				if i == len(rows)-1 {
					bottom = 0
				}
				return layout.Inset{Bottom: bottom, Right: 4}.Layout(gtx, rows[i])
			})
		})
	}, &m.cancel, &m.primary)
	return dims
}

// layoutSearch draws the message search panel; it has zero height closed.
func (m *modalState) layoutSearch(gtx layout.Context, u *UI) layout.Dimensions {
	m.searchPanelH = 0
	if !m.searchOpen {
		return layout.Dimensions{}
	}
	if m.searchClose.Clickable.Clicked(gtx) {
		m.searchOpen = false
		return layout.Dimensions{}
	}
	if m.searchFocus {
		gtx.Execute(key.FocusCmd{Tag: &m.searchInput.Editor})
		m.searchFocus = false
	}
	for {
		ev, ok := m.searchInput.Editor.Update(gtx)
		if !ok {
			break
		}
		if _, is := ev.(widget.ChangeEvent); is {
			m.searchDirty = true
			m.searchDue = gtx.Now.Add(150 * time.Millisecond)
		}
	}
	if m.searchDirty {
		if !gtx.Now.Before(m.searchDue) {
			m.searchDirty = false
			m.runSearch(u)
		} else {
			gtx.Execute(op.InvalidateCmd{At: m.searchDue})
		}
	}
	for i := range m.searchHits {
		h := m.searchHits[i]
		row, ok := m.searchRows[h.ID]
		if !ok {
			row = new(widget.Clickable)
			m.searchRows[h.ID] = row
		}
		if row.Clicked(gtx) {
			m.searchOpen = false
			u.selectChat(h.ChatID, h.ID)
			return layout.Dimensions{}
		}
	}
	w := gtx.Constraints.Max.X
	_ = w
	dims := layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			size := gtx.Constraints.Min
			fillRect(gtx, image.Rect(0, 0, size.X, size.Y), u.pal.Panel)
			fillRect(gtx, image.Rect(0, size.Y-gtx.Dp(1), size.X, size.Y), u.pal.Border)
			return layout.Dimensions{Size: size}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: 8, Bottom: 8, Left: 14, Right: 14}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return m.searchInput.Layout(gtx, u.pal, u.th, "Search messages")
							}),
							hgap(8),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.searchAll.Layout(gtx, u.pal, u.th) }),
							hgap(4),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.searchClose.Layout(gtx, u.pal, u.pal.TextMuted) }),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if len(m.searchHits) == 0 {
							if m.searchInput.Editor.Text() == "" {
								return layout.Dimensions{}
							}
							return layout.Inset{Top: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return label(gtx, u.th, "No matches", 12, u.pal.TextMuted, font.Normal, 1)
							})
						}
						return layout.Inset{Top: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							if max := gtx.Dp(180); gtx.Constraints.Max.Y > max {
								gtx.Constraints.Max.Y = max
							}
							return m.hitList.Layout(gtx, len(m.searchHits), func(gtx layout.Context, i int) layout.Dimensions {
								h := m.searchHits[i]
								name := h.SenderID
								if it, ok := u.itemByID(h.ChatID); ok {
									name = it.Name
								}
								return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									row := m.searchRows[h.ID]
									return row.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return layout.Stack{}.Layout(gtx,
											layout.Expanded(func(gtx layout.Context) layout.Dimensions {
												r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
												fillRRect(gtx, r, 6, u.pal.Header)
												return layout.Dimensions{Size: gtx.Constraints.Min}
											}),
											layout.Stacked(func(gtx layout.Context) layout.Dimensions {
												gtx.Constraints.Min.X = gtx.Constraints.Max.X
												return layout.Inset{Top: 6, Bottom: 6, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
														layout.Rigid(func(gtx layout.Context) layout.Dimensions {
															return label(gtx, u.th, h.Body, 12, u.pal.Text, font.Normal, 1)
														}),
														layout.Rigid(func(gtx layout.Context) layout.Dimensions {
															return label(gtx, u.th, name+" · "+formatTime(h.CreatedAt), 11, u.pal.TextMuted, font.Normal, 1)
														}),
													)
												})
											}),
										)
									})
								})
							})
						})
					}),
				)
			})
		}),
	)
	m.searchPanelH = dims.Size.Y
	return dims
}

// runSearch queries messages in the selected scope.
func (m *modalState) runSearch(u *UI) {
	q := strings.TrimSpace(m.searchInput.Editor.Text())
	if q == "" {
		m.searchHits = nil
		return
	}
	chat := u.activeID
	if m.searchAll.Bool.Value {
		chat = ""
	}
	m.searchHits, _ = u.svc.SearchMessages(q, chat)
}

type lightboxItem struct {
	msg *app.MessageView
	tr  *storage.TransferRecord
}

// chatImageItems returns all image transfers and their parent messages in the active chat.
func chatImageItems(u *UI) []lightboxItem {
	var out []lightboxItem
	for i := range u.chat.messages {
		mv := &u.chat.messages[i]
		tr := mv.Transfer
		if tr != nil && !tr.IsFolder && isImageFile(tr.FileName) && tr.LocalPath != "" {
			out = append(out, lightboxItem{msg: mv, tr: tr})
		}
	}
	return out
}

func lightboxFitScale(sz image.Point, availW, availH int, pxPerDp float32) float32 {
	if sz.X <= 0 || sz.Y <= 0 || availW <= 0 || availH <= 0 {
		return 1
	}
	s := float32(availW) / float32(sz.X)
	if sy := float32(availH) / float32(sz.Y); sy < s {
		s = sy
	}
	maxFit := pxPerDp * 2
	if maxFit < 2 {
		maxFit = 2
	}
	if s > maxFit {
		s = maxFit
	}
	if s <= 0 {
		s = 1
	}
	return s
}

// applyLightboxZoom scales around pivot inside the viewport while keeping the
// pixel under pivot stationary on screen.
func applyLightboxZoom(curScale, targetScale, minScale, maxScale float32, pivot, vpCenter, pan f32.Point) (float32, f32.Point) {
	if curScale <= 0 {
		curScale = 1
	}
	if targetScale < minScale {
		targetScale = minScale
	}
	if targetScale > maxScale {
		targetScale = maxScale
	}
	ratio := targetScale / curScale
	newPan := f32.Point{
		X: (pivot.X - vpCenter.X) - (pivot.X-vpCenter.X-pan.X)*ratio,
		Y: (pivot.Y - vpCenter.Y) - (pivot.Y-vpCenter.Y-pan.Y)*ratio,
	}
	return targetScale, newPan
}

func clampLightboxPan(pan f32.Point, vpW, vpH int, drawW, drawH float32, edgePad float32) f32.Point {
	maxX := (drawW - float32(vpW)) / 2
	if maxX <= 0 {
		pan.X = 0
	} else {
		maxX += edgePad
		if pan.X > maxX {
			pan.X = maxX
		} else if pan.X < -maxX {
			pan.X = -maxX
		}
	}
	maxY := (drawH - float32(vpH)) / 2
	if maxY <= 0 {
		pan.Y = 0
	} else {
		maxY += edgePad
		if pan.Y > maxY {
			pan.Y = maxY
		} else if pan.Y < -maxY {
			pan.Y = -maxY
		}
	}
	return pan
}

// layoutLightbox shows an image over a dark WhatsApp-style backdrop with
// point-centered zoom (Ctrl+Scroll / wheel / pinch, Ctrl+/-/0, toolbar buttons),
// drag-to-pan, Copy, Save, Open, Close, and Prev/Next navigation.
func (m *modalState) layoutLightbox(gtx layout.Context, u *UI, win image.Point) layout.Dimensions {
	if m.lightboxClose.Clickable.Clicked(gtx) {
		m.kind = modalNone
		return layout.Dimensions{}
	}

	var curItem *lightboxItem
	var items []lightboxItem
	curIdx := -1
	if m.lightboxKey != "" {
		items = chatImageItems(u)
		for i := range items {
			if items[i].tr.TransferID == m.lightboxKey {
				curItem = &items[i]
				curIdx = i
				break
			}
		}
	}

	goPrev := curIdx > 0 && m.lightboxPrev.Clickable.Clicked(gtx)
	goNext := curIdx >= 0 && curIdx < len(items)-1 && m.lightboxNext.Clickable.Clicked(gtx)
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameLeftArrow})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press && curIdx > 0 {
			goPrev = true
		}
	}
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameRightArrow})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press && curIdx >= 0 && curIdx < len(items)-1 {
			goNext = true
		}
	}
	if goPrev {
		m.openLightbox(items[curIdx-1].tr.TransferID)
		return layout.Dimensions{Size: win}
	}
	if goNext {
		m.openLightbox(items[curIdx+1].tr.TransferID)
		return layout.Dimensions{Size: win}
	}

	var curTR *storage.TransferRecord
	if curItem != nil {
		curTR = curItem.tr
	}

	if m.lightboxKey != "" {
		if frames, totalMs, gifSz, isGIF := u.media.GIF(m.lightboxKey); isGIF {
			activeFrameNext(gtx, frames, totalMs, &m.lightboxOp)
			_ = gifSz
		} else if m.lightboxOp.Size().X == 0 {
			if img, ok := u.media.Full(m.lightboxKey); ok && img != nil {
				m.lightboxImg = img
				m.lightboxOp = paint.NewImageOp(toRGBA(img))
			} else if curTR != nil {
				u.media.Request(m.lightboxKey, curTR.LocalPath, func(d decodedImage) { u.Post("ui:media", d) })
			}
		}
	} else if m.lightboxOp.Size().X == 0 {
		if len(m.lightboxPending) > 0 {
			if img, _, err := image.Decode(bytes.NewReader(m.lightboxPending)); err == nil {
				m.lightboxImg = img
				m.lightboxOp = paint.NewImageOp(toRGBA(img))
			}
		} else if m.lightboxPath != "" {
			if d := decodePreview(m.lightboxPath); d.Full != nil {
				m.lightboxImg = d.Full
				m.lightboxOp = paint.NewImageOp(toRGBA(d.Full))
			}
		}
	}

	if m.lightboxCopyBtn.Clickable.Clicked(gtx) {
		switch {
		case curTR != nil && curTR.LocalPath != "":
			u.copyImageFile(curTR.LocalPath)
		case m.lightboxPath != "":
			u.copyImageFile(m.lightboxPath)
		case m.lightboxImg != nil:
			u.copyImage(m.lightboxImg)
		}
	}
	if m.lightboxOpenBtn.Clickable.Clicked(gtx) {
		if curTR != nil && curTR.LocalPath != "" {
			u.svc.OpenPath(curTR.LocalPath)
		} else if m.lightboxPath != "" {
			u.svc.OpenPath(m.lightboxPath)
		}
	}
	if m.lightboxSaveBtn.Clickable.Clicked(gtx) {
		srcPath := m.lightboxPath
		name := m.lightboxName
		if curTR != nil {
			srcPath = curTR.LocalPath
			name = curTR.FileName
		}
		rawBytes := m.lightboxPending
		if name == "" {
			name = "image.png"
		}
		go func() {
			dest, err := zenity.SelectFileSave(zenity.Filename(name))
			if err != nil || dest == "" {
				return
			}
			if len(rawBytes) > 0 {
				if err := os.WriteFile(dest, rawBytes, 0o644); err != nil {
					u.Post("ui:pick-error", err)
					return
				}
			} else if srcPath != "" {
				in, err := os.Open(srcPath)
				if err != nil {
					u.Post("ui:pick-error", err)
					return
				}
				defer in.Close()
				out, err := os.Create(dest)
				if err != nil {
					u.Post("ui:pick-error", err)
					return
				}
				_, copyErr := io.Copy(out, in)
				closeErr := out.Close()
				if copyErr != nil || closeErr != nil {
					u.Post("ui:pick-error", copyErr)
					return
				}
			}
			u.Post("notify:toast", app.ToastEvent{Kind: "sent", Title: "Saved", Body: filepath.Base(dest)})
		}()
	}

	headerH := gtx.Dp(56)
	vpW := win.X
	vpH := max(1, win.Y-headerH)
	vpCenter := f32.Pt(float32(vpW)/2, float32(vpH)/2)

	sz := m.lightboxOp.Size()
	availW := max(gtx.Dp(140), vpW-gtx.Dp(112))
	availH := max(gtx.Dp(120), vpH-gtx.Dp(36))
	fitScale := lightboxFitScale(sz, availW, availH, gtx.Metric.PxPerDp)
	minScale := fitScale * 0.4
	if minScale > 0.2 {
		minScale = 0.2
	}
	maxScale := fitScale * 8.0
	if maxScale < 8.0 {
		maxScale = 8.0
	}

	curScale := fitScale
	if m.lightboxScale > 0 {
		curScale = m.lightboxScale
	}
	edgePad := float32(gtx.Dp(40))

	zoomAround := func(target float32, pivot f32.Point) {
		if sz.X <= 0 || sz.Y <= 0 {
			return
		}
		ns, np := applyLightboxZoom(curScale, target, minScale, maxScale, pivot, vpCenter, m.lightboxPan)
		curScale = ns
		m.lightboxScale = ns
		m.lightboxPan = clampLightboxPan(np, vpW, vpH, float32(sz.X)*ns, float32(sz.Y)*ns, edgePad)
	}

	// Toolbar zoom buttons.
	if m.lightboxZoomIn.Clickable.Clicked(gtx) {
		zoomAround(curScale*1.25, vpCenter)
	}
	if m.lightboxZoomOut.Clickable.Clicked(gtx) {
		zoomAround(curScale/1.25, vpCenter)
	}
	if m.lightboxZoomPct.Clickable.Clicked(gtx) {
		zoomAround(1.0, vpCenter)
	}
	if m.lightboxFitBtn.Clickable.Clicked(gtx) {
		m.lightboxScale = 0
		m.lightboxPan = f32.Point{}
		curScale = fitScale
	}

	// Keyboard zoom shortcuts: Ctrl++/+/Ctrl+-/-/Ctrl+0/0/Ctrl+1/1.
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: key.Name("+"), Optional: key.ModShortcut | key.ModShift},
			key.Filter{Name: key.Name("-"), Optional: key.ModShortcut | key.ModShift},
			key.Filter{Name: key.Name("0"), Optional: key.ModShortcut},
			key.Filter{Name: key.Name("1"), Optional: key.ModShortcut},
		)
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			switch ke.Name {
			case "+":
				zoomAround(curScale*1.25, vpCenter)
			case "-":
				zoomAround(curScale/1.25, vpCenter)
			case "0":
				m.lightboxScale = 0
				m.lightboxPan = f32.Point{}
				curScale = fitScale
			case "1":
				zoomAround(1.0, vpCenter)
			}
		}
	}

	// Dark full-window backdrop (like WhatsApp Web media viewer).
	fillRect(gtx, image.Rect(0, 0, win.X, win.Y), color.NRGBA{A: 0xe8, R: 0x0b, G: 0x10, B: 0x14})

	// Viewport area below header: handles cursor-anchored scroll/Ctrl+scroll/pinch zoom,
	// drag-to-pan, double-click zoom, and click-outside-to-close.
	vpOff := op.Offset(image.Pt(0, headerH)).Push(gtx.Ops)
	vpClip := clip.Rect(image.Rect(0, 0, vpW, vpH)).Push(gtx.Ops)

	// Register pointer events on the viewport in viewport-local coordinates.
	event.Op(gtx.Ops, &m.lightboxVpTag)
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  &m.lightboxVpTag,
			Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: -2400, Max: 2400},
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Scroll:
			if pe.Scroll.Y != 0 && sz.X > 0 {
				// Windows sends negative Scroll.Y when scrolling up / pinching out (zoom in).
				steps := float64(-pe.Scroll.Y) / 120.0
				factor := float32(math.Pow(1.15, steps))
				zoomAround(curScale*factor, pe.Position)
			}
		case pointer.Press:
			if pe.Buttons.Contain(pointer.ButtonPrimary) {
				pt := image.Pt(int(pe.Position.X), int(pe.Position.Y))
				if pt.In(m.lightboxImgRect) {
					m.lightboxDragging = true
					m.lightboxOutPress = false
					m.lightboxDragMoved = false
					m.lightboxDragStart = pe.Position
					m.lightboxDragLast = pe.Position
				} else {
					m.lightboxOutPress = true
					m.lightboxDragging = false
					m.lightboxDragMoved = false
				}
			}
		case pointer.Drag:
			if m.lightboxDragging {
				dx := pe.Position.X - m.lightboxDragLast.X
				dy := pe.Position.Y - m.lightboxDragLast.Y
				if !m.lightboxDragMoved {
					tx := pe.Position.X - m.lightboxDragStart.X
					ty := pe.Position.Y - m.lightboxDragStart.Y
					if tx*tx+ty*ty > 16 {
						m.lightboxDragMoved = true
					}
				}
				if m.lightboxDragMoved && sz.X > 0 {
					np := f32.Point{X: m.lightboxPan.X + dx, Y: m.lightboxPan.Y + dy}
					m.lightboxPan = clampLightboxPan(np, vpW, vpH, float32(sz.X)*curScale, float32(sz.Y)*curScale, edgePad)
				}
				m.lightboxDragLast = pe.Position
			}
		case pointer.Release:
			if m.lightboxOutPress && !m.lightboxDragMoved {
				pt := image.Pt(int(pe.Position.X), int(pe.Position.Y))
				if !pt.In(m.lightboxImgRect) {
					m.kind = modalNone
					vpClip.Pop()
					vpOff.Pop()
					return layout.Dimensions{Size: win}
				}
			} else if m.lightboxDragging && !m.lightboxDragMoved && sz.X > 0 {
				dt := gtx.Now.Sub(m.lightboxLastClick)
				dx := pe.Position.X - m.lightboxLastPos.X
				dy := pe.Position.Y - m.lightboxLastPos.Y
				if dt > 0 && dt < 350*time.Millisecond && dx*dx+dy*dy < 100 {
					if m.lightboxScale > 0 && math.Abs(float64(curScale-fitScale)) > 0.05 {
						m.lightboxScale = 0
						m.lightboxPan = f32.Point{}
						curScale = fitScale
					} else {
						zoomAround(fitScale*2.2, pe.Position)
					}
					m.lightboxLastClick = time.Time{}
				} else {
					m.lightboxLastClick = gtx.Now
					m.lightboxLastPos = pe.Position
				}
			}
			m.lightboxDragging = false
			m.lightboxOutPress = false
			m.lightboxDragMoved = false
		case pointer.Cancel:
			m.lightboxDragging = false
			m.lightboxOutPress = false
			m.lightboxDragMoved = false
		}
	}

	if sz.X > 0 && sz.Y > 0 {
		drawW := float32(sz.X) * curScale
		drawH := float32(sz.Y) * curScale
		m.lightboxPan = clampLightboxPan(m.lightboxPan, vpW, vpH, drawW, drawH, edgePad)
		w := max(1, int(drawW+0.5))
		h := max(1, int(drawH+0.5))
		imgX := int(vpCenter.X + m.lightboxPan.X - float32(w)/2)
		imgY := int(vpCenter.Y + m.lightboxPan.Y - float32(h)/2)
		m.lightboxImgRect = image.Rect(imgX, imgY, imgX+w, imgY+h)

		imgOff := op.Offset(image.Pt(imgX, imgY)).Push(gtx.Ops)
		imgCl := clip.UniformRRect(image.Rect(0, 0, w, h), gtx.Dp(6)).Push(gtx.Ops)
		paintSprite(gtx, m.lightboxOp, image.Rect(0, 0, w, h))
		if drawW > float32(vpW) || drawH > float32(vpH) {
			if m.lightboxDragging {
				pointer.CursorGrabbing.Add(gtx.Ops)
			} else {
				pointer.CursorGrab.Add(gtx.Ops)
			}
		}
		imgCl.Pop()
		imgOff.Pop()
	}
	vpClip.Pop()
	vpOff.Pop()

	// Prev / Next arrows for multi-image chats (placed above viewport).
	arrowBg := color.NRGBA{A: 0x99, R: 0x1a, G: 0x22, B: 0x28}
	if curIdx > 0 {
		off := op.Offset(image.Pt(gtx.Dp(14), headerH+(vpH-gtx.Dp(36))/2)).Push(gtx.Ops)
		fillRRect(gtx, image.Rect(0, 0, gtx.Dp(36), gtx.Dp(36)), 18, arrowBg)
		m.lightboxPrev.Layout(gtx, u.pal, white)
		off.Pop()
	}
	if curIdx >= 0 && curIdx < len(items)-1 {
		off := op.Offset(image.Pt(win.X-gtx.Dp(50), headerH+(vpH-gtx.Dp(36))/2)).Push(gtx.Ops)
		fillRRect(gtx, image.Rect(0, 0, gtx.Dp(36), gtx.Dp(36)), 18, arrowBg)
		m.lightboxNext.Layout(gtx, u.pal, white)
		off.Pop()
	}

	// Top header bar (sender, timestamp, filename, count on left; zoom + file controls on right).
	m.lightboxZoomPct.Text = strconv.Itoa(max(1, int(curScale*100+0.5))) + "%"
	titleText := "Attachment preview"
	subText := m.lightboxName
	if curItem != nil {
		sender := peerName(u, curItem.msg.SenderID)
		if curItem.msg.IsOutgoing {
			sender = "You"
		}
		if t := formatTime(curItem.msg.CreatedAt); t != "" {
			titleText = sender + " · " + t
		} else {
			titleText = sender
		}
		subText = curTR.FileName
		if len(items) > 1 {
			subText = subText + "  (" + strconv.Itoa(curIdx+1) + " / " + strconv.Itoa(len(items)) + ")"
		}
	}
	fillRect(gtx, image.Rect(0, 0, win.X, headerH), color.NRGBA{A: 0xc8, R: 0x0b, G: 0x10, B: 0x14})
	hArea := clip.Rect(image.Rect(0, 0, win.X, headerH)).Push(gtx.Ops)
	event.Op(gtx.Ops, &m.lightboxHeaderTag)
	hArea.Pop()

	hdrGtx := gtx
	hdrGtx.Constraints = layout.Exact(image.Pt(win.X, headerH))
	layout.Inset{Left: 14, Right: 12}.Layout(hdrGtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = 0
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, u.th, titleText, 13, white, font.Medium, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, u.th, subText, 11, color.NRGBA{A: 0xb0, R: 0xff, G: 0xff, B: 0xff}, font.Normal, 1)
					}),
				)
			}),
			hgap(8),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.lightboxZoomOut.Layout(gtx, u.pal, u.th) }),
			hgap(4),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.lightboxZoomPct.Layout(gtx, u.pal, u.th) }),
			hgap(4),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.lightboxZoomIn.Layout(gtx, u.pal, u.th) }),
			hgap(4),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.lightboxFitBtn.Layout(gtx, u.pal, u.th) }),
			hgap(6),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.lightboxCopyBtn.Layout(gtx, u.pal, u.th) }),
			hgap(4),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.lightboxSaveBtn.Layout(gtx, u.pal, u.th) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if curTR == nil && m.lightboxPath == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.lightboxOpenBtn.Layout(gtx, u.pal, u.th)
				})
			}),
			hgap(6),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return m.lightboxClose.Layout(gtx, u.pal, white) }),
		)
	})
	return layout.Dimensions{Size: win}
}

func (m *modalState) layoutClearChat(gtx layout.Context, u *UI, win image.Point) layout.Dimensions {
	if m.cancel.Clickable.Clicked(gtx) {
		m.kind = modalNone
	}
	if m.clearConfirm.Clickable.Clicked(gtx) {
		if u.activeID != "" {
			_ = u.svc.ClearChat(u.activeID)
		}
		m.kind = modalNone
	}
	return m.dialog(gtx, u, win, "Clear chat", func(gtx layout.Context, st *vstack) layout.Dimensions {
		return st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, u.th, "Delete all messages in this chat from your device?", 14, u.pal.Text, font.Normal, 0)
		})
	}, &m.cancel, &m.clearConfirm)
}

func (m *modalState) layoutGroupInfo(gtx layout.Context, u *UI, win image.Point) layout.Dimensions {
	if m.cancel.Clickable.Clicked(gtx) {
		m.kind = modalNone
	}
	if m.leaveGroup.Clickable.Clicked(gtx) {
		if err := u.svc.LeaveGroup(m.groupEditID); err != nil {
			u.toast("error", "Group", err.Error())
		} else {
			if u.activeID == m.groupEditID {
				u.activeID = ""
				u.chat.hidden()
			}
			m.kind = modalNone
			u.toast("sent", "Left group", "You left the group")
		}
	}
	if m.primary.Clickable.Clicked(gtx) {
		name := strings.TrimSpace(m.groupName.Editor.Text())
		ids := m.checkedIDs(u, false)
		if name == "" || len(ids) == 0 {
			u.toast("error", "Group", "Enter a group name and select at least one member")
		} else if _, err := u.svc.UpdateGroup(m.groupEditID, name, ids); err != nil {
			u.toast("error", "Group", err.Error())
		} else {
			m.kind = modalNone
			u.toast("sent", "Updated", "Group updated")
		}
	}
	return m.dialog(gtx, u, win, "Group info", func(gtx layout.Context, st *vstack) layout.Dimensions {
		st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return m.field(gtx, u, "Group name", &m.groupName, "Team")
		})
		return st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, u.th, "Members", 13, u.pal.Text, font.Normal, 1)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.checklist(gtx, u, false)
					})
				}),
			)
		})
	}, &m.leaveGroup, &m.cancel, &m.primary)
}

func (m *modalState) layoutPeerInfo(gtx layout.Context, u *UI, win image.Point) layout.Dimensions {
	it, ok := u.itemByID(m.peerInfoID)
	if !ok {
		m.kind = modalNone
		return layout.Dimensions{}
	}
	if m.cancel.Clickable.Clicked(gtx) {
		m.kind = modalNone
	}
	if m.resetFP.Clickable.Clicked(gtx) {
		if err := u.svc.ResetPeerFingerprint(it.ID); err != nil {
			u.toast("error", "Fingerprint", err.Error())
		} else {
			u.toast("sent", "Reset", "TLS fingerprint cleared; will re-verify on next connect")
		}
	}
	if m.removePeer.Clickable.Clicked(gtx) {
		if err := u.svc.RemovePeer(it.ID); err != nil {
			u.toast("error", "Peer", err.Error())
		} else {
			if u.activeID == it.ID {
				u.activeID = ""
				u.chat.hidden()
			}
			m.kind = modalNone
			u.toast("sent", "Removed", "Peer and chat removed")
		}
	}
	fp := it.CertFingerprint
	if fp == "" {
		fp = "Not verified yet (connect or send a message first)"
	}
	addr := it.IP
	if addr != "" && it.Port > 0 {
		addr += ":" + strconv.Itoa(it.Port)
	}
	if addr == "" {
		addr = "Unknown"
	}
	return m.dialog(gtx, u, win, "Peer info", func(gtx layout.Context, st *vstack) layout.Dimensions {
		st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, u.th, "Name: "+it.DisplayName, 13, u.pal.Text, font.Medium, 1)
		})
		st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, u.th, "Address: "+addr, 13, u.pal.TextMuted, font.Normal, 1)
		})
		st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, u.th, "TLS Fingerprint (SHA-256):", 12, u.pal.TextMuted, font.Normal, 1)
		})
		return st.push(gtx, func(gtx layout.Context) layout.Dimensions {
			return labelMono(gtx, u.th, fp, 11, u.pal.Text)
		})
	}, &m.removePeer, &m.resetFP, &m.cancel)
}
