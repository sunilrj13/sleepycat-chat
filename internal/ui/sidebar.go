package ui

import (
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"lanmsg/internal/app"
	"lanmsg/internal/ui/theme"
)

// Self statuses offered by the footer select, in the web UI's order.
var statusOptions = []string{"Available", "Busy", "In Meeting", "Away"}

// sidebarState holds the widgets of the action rail, the chat list and the
// profile footer.
type sidebarState struct {
	filter    string // "all" | "online" | "unread"
	filterBtn [3]widget.Clickable
	search    TextField
	list      layout.List

	railGroup, railBroadcast, railAdd, railSearch, railSettings IconButton
	statusBtn                                                   widget.Clickable
	statusMenu                                                  *Menu

	// stable per-chat widgets, keyed "row:<id>" and "pin:<id>"
	rows map[string]*widget.Clickable

	// cached filtered sidebar items
	filteredValid  bool
	filteredItems  []app.SidebarItem
	lastQuery      string
	lastFilter     string
	lastItemsCount int
	lastItemsHead  string
	lastItemsVer   uint64
}

func newSidebarState() sidebarState {
	s := sidebarState{filter: "all", rows: map[string]*widget.Clickable{}, statusMenu: newMenu(len(statusOptions))}
	s.search.Style = FieldBare
	s.search.Editor.SingleLine = true
	s.list.Axis = layout.Vertical
	s.railGroup = IconButton{Icon: theme.IconGroup}
	s.railBroadcast = IconButton{Icon: theme.IconBroadcast}
	s.railAdd = IconButton{Icon: theme.IconAddPeer}
	s.railSearch = IconButton{Icon: theme.IconSearch}
	s.railSettings = IconButton{Icon: theme.IconSettings}
	return s
}

// click returns the stable clickable stored under key.
func (s *sidebarState) click(key string) *widget.Clickable {
	c, ok := s.rows[key]
	if !ok {
		c = new(widget.Clickable)
		s.rows[key] = c
	}
	return c
}

// FilterSidebarItems applies the All/Online/Unread tab and the search box,
// exactly like renderSidebar() in the web UI. Order is preserved.
func FilterSidebarItems(items []app.SidebarItem, query, tab string) []app.SidebarItem {
	query = strings.ToLower(strings.TrimSpace(query))
	out := make([]app.SidebarItem, 0, len(items))
	for _, it := range items {
		switch tab {
		case "online":
			if !it.Online {
				continue
			}
		case "unread":
			if it.UnreadCount <= 0 {
				continue
			}
		}
		if query != "" &&
			!strings.Contains(strings.ToLower(it.Name), query) &&
			!strings.Contains(strings.ToLower(it.DisplayName), query) &&
			!strings.Contains(strings.ToLower(it.IP), query) {
			continue
		}
		out = append(out, it)
	}
	return out
}

// selectChat switches the conversation and loads its first page.
func (u *UI) selectChat(chatID, highlightID string) {
	if u.comp.drafts == nil {
		u.comp.drafts = map[string]string{}
	}
	if u.activeID != "" && u.activeID != chatID {
		cur := u.comp.editor.Editor.Text()
		if strings.TrimSpace(cur) != "" {
			u.comp.drafts[u.activeID] = cur
		} else {
			delete(u.comp.drafts, u.activeID)
		}
		if draft := u.comp.drafts[chatID]; draft != "" {
			u.comp.editor.Editor.SetText(draft)
			n := len([]rune(draft))
			u.comp.editor.Editor.SetCaret(n, n)
		} else {
			u.comp.editor.Editor.SetText("")
		}
	}
	u.activeID = chatID
	u.comp.pending = nil
	u.comp.replyTo = nil
	u.comp.editingMsg = nil
	u.comp.emojiOpen = false
	u.comp.focusPending = true
	u.chat.moreOpen = false
	u.sb.statusMenu.open = false
	u.chat.highlightID = highlightID
	u.chat.loadFirstPage(u)
	u.svc.MarkAsRead(chatID)
}

// activeItem returns the sidebar entry of the open conversation.
func (u *UI) activeItem() (app.SidebarItem, bool) {
	return u.itemByID(u.activeID)
}

// setItems replaces the sidebar list and refreshes the O(1) lookup index.
func (u *UI) setItems(items []app.SidebarItem) {
	u.items = items
	u.itemsVer++
	m := make(map[string]app.SidebarItem, len(items))
	for _, it := range items {
		m[it.ID] = it
	}
	u.itemsByID = m
}

// itemByID finds a sidebar entry by id in O(1).
func (u *UI) itemByID(id string) (app.SidebarItem, bool) {
	if u.itemsByID != nil {
		it, ok := u.itemsByID[id]
		return it, ok
	}
	for _, it := range u.items {
		if it.ID == id {
			return it, true
		}
	}
	return app.SidebarItem{}, false
}

// layout draws the rail, the chat list column and the footer.
func (s *sidebarState) layout(gtx layout.Context, u *UI) layout.Dimensions {
	rail := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		w := gtx.Dp(railW)
		h := gtx.Constraints.Max.Y
		b := max(1, gtx.Dp(1))
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		fillRect(gtx, image.Rect(0, 0, w, h), u.pal.Header)
		fillRect(gtx, image.Rect(w-b, 0, w, h), u.pal.Border)
		return layout.Inset{Top: 10, Bottom: 10, Left: 4, Right: 5}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				railItem(&s.railGroup, u),
				railGap,
				railItem(&s.railBroadcast, u),
				railGap,
				railItem(&s.railAdd, u),
				railGap,
				railItem(&s.railSearch, u),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: image.Pt(0, gtx.Constraints.Min.Y)}
				}),
				railItem(&s.railSettings, u),
			)
		})
	})

	// Rail clicks open the corresponding dialogs.
	if s.railGroup.Clickable.Clicked(gtx) {
		u.modal.openGroup(u)
	}
	if s.railBroadcast.Clickable.Clicked(gtx) {
		u.modal.openBroadcast(u)
	}
	if s.railAdd.Clickable.Clicked(gtx) {
		u.modal.openAddIP(u)
	}
	if s.railSearch.Clickable.Clicked(gtx) {
		u.openSearch(true)
	}
	if s.railSettings.Clickable.Clicked(gtx) {
		u.modal.openSettings(u)
	}

	col := layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		w := gtx.Constraints.Min.X
		h := gtx.Constraints.Max.Y
		fillRect(gtx, image.Rect(0, 0, w, h), u.pal.Panel)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.layoutSearch(gtx, u) }),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return s.layoutList(gtx, u) }),
		)
	})

	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, rail, col)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.layoutFooter(gtx, u) }),
	)
	x := dims.Size.X
	b := max(1, gtx.Dp(1))
	fillRect(gtx, image.Rect(x-b, 0, x, dims.Size.Y), u.pal.Border)
	return dims
}

func railItem(b *IconButton, u *UI) layout.FlexChild {
	return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return b.Layout(gtx, u.pal, u.pal.TextMuted)
	})
}

var railGap = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
	return layout.Dimensions{Size: image.Pt(0, gtx.Dp(8))}
})

// layoutSearch draws the search input and the All/Online/Unread pills.
func (s *sidebarState) layoutSearch(gtx layout.Context, u *UI) layout.Dimensions {
	return layout.Inset{Top: 8, Bottom: 8, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				gtx.Constraints.Min.Y = gtx.Dp(33)
				return s.search.Layout(gtx, u.pal, u.th, "Search")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						filterPill(&s.filterBtn[0], "all", "All", s, u),
						pillGap,
						filterPill(&s.filterBtn[1], "online", "Online", s, u),
						pillGap,
						filterPill(&s.filterBtn[2], "unread", "Unread", s, u),
					)
				})
			}),
		)
	})
}

var pillGap = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
	return layout.Dimensions{Size: image.Pt(gtx.Dp(6), 0)}
})

func filterPill(c *widget.Clickable, value, text string, s *sidebarState, u *UI) layout.FlexChild {
	return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		if c.Clicked(gtx) {
			s.filter = value
		}
		bg, fg := u.pal.Header, u.pal.TextMuted
		if s.filter == value {
			bg, fg = theme.Mix(u.pal.Accent, color.NRGBA{}, 0.82), u.pal.AccentDark
		}
		return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Stack{Alignment: layout.Center}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
					fillRRect(gtx, r, 999, bg)
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 4, Bottom: 4, Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, u.th, text, 12, fg, font.Medium, 1)
					})
				}),
			)
		})
	})
}

// layoutList draws the filtered chats.
func (s *sidebarState) layoutList(gtx layout.Context, u *UI) layout.Dimensions {
	q := s.search.Editor.Text()
	head := ""
	if len(u.items) > 0 {
		head = u.items[0].ID + ":" + u.items[0].LastMessage
	}
	if !s.filteredValid || q != s.lastQuery || s.filter != s.lastFilter ||
		len(u.items) != s.lastItemsCount || head != s.lastItemsHead || u.itemsVer != s.lastItemsVer {
		s.filteredItems = FilterSidebarItems(u.items, q, s.filter)
		s.lastQuery = q
		s.lastFilter = s.filter
		s.lastItemsCount = len(u.items)
		s.lastItemsHead = head
		s.lastItemsVer = u.itemsVer
		s.filteredValid = true
	}
	items := s.filteredItems
	d := s.list.Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
		return s.layoutRow(gtx, u, items[i])
	})
	if d.Size.X < gtx.Constraints.Min.X {
		d.Size.X = gtx.Constraints.Min.X
	}
	if d.Size.Y < gtx.Constraints.Min.Y {
		d.Size.Y = gtx.Constraints.Min.Y
	}
	return d
}

// layoutRow draws one chat row.
func (s *sidebarState) layoutRow(gtx layout.Context, u *UI, it app.SidebarItem) layout.Dimensions {
	row := s.click("row:" + it.ID)
	pin := s.click("pin:" + it.ID)
	active := it.ID == u.activeID
	bg := color.NRGBA{}
	if active {
		bg = u.pal.Active
	} else if row.Hovered() {
		bg = u.pal.Hover
	}
	if row.Clicked(gtx) {
		u.selectChat(it.ID, "")
	}
	return layout.Stack{}.Layout(gtx,
		// Background and the 45% border underneath, painted first.
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			size := gtx.Constraints.Min
			fillRect(gtx, image.Rect(0, 0, size.X, size.Y), bg)
			fillRect(gtx, image.Rect(0, size.Y-gtx.Dp(1), size.X-gtx.Dp(1), size.Y), theme.Alpha(u.pal.Border, 115))
			return layout.Dimensions{Size: size}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return passClickable(gtx, row, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 10, Bottom: 10, Left: 14, Right: 14}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							av := Avatar{Name: it.Name, Group: it.Kind == "group", Online: it.Online}
							return av.Layout(gtx, u.pal, u.th)
						}),
						hgap(10),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return s.layoutRowBody(gtx, u, it, pin)
						}),
					)
				})
			})
		}),
	)
}

func hgap(d unit.Dp) layout.FlexChild {
	return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(gtx.Dp(d), 0)}
	})
}

// layoutRowBody draws name, time, snippet and badges.
func (s *sidebarState) layoutRowBody(gtx layout.Context, u *UI, it app.SidebarItem, pin *widget.Clickable) layout.Dimensions {
	name := it.Name
	if it.IsSelf {
		name += " (You)"
	}
	nameCol := u.pal.Text
	if it.Kind == "dm" && !it.Online {
		nameCol = theme.Alpha(nameCol, 0xb8) // opacity .72
	}
	snippet := ""
	if u.comp.typing[it.ID] {
		snippet = "typing..."
	} else if it.LastMessage != "" {
		snippet = it.LastMessage
	} else if it.Kind == "group" {
		snippet = memberCount(it)
	} else if it.Online {
		snippet = it.StatusText
		if snippet == "" {
			snippet = it.IP
		}
		if snippet == "" {
			snippet = "online"
		}
	} else {
		snippet = "offline"
	}
	gtx.Constraints.Min.Y = 0
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, u.th, name, 14, nameCol, font.Medium, 1)
				}),
				hgap(6),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, u.th, formatTime(it.LastMessageAt), 11, u.pal.TextMuted, font.Normal, 1)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, u.th, snippet, 12, u.pal.TextMuted, font.Normal, 1)
					}),
					hgap(6),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutBadges(gtx, u, it, pin)
					}),
				)
			})
		}),
	)
}

func memberCount(it app.SidebarItem) string {
	n := len(it.MemberIDs)
	if n == 1 {
		return "1 member"
	}
	return itoa(n) + " members"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// layoutBadges draws mute, pin and unread markers at the row's right edge.
func (s *sidebarState) layoutBadges(gtx layout.Context, u *UI, it app.SidebarItem, pin *widget.Clickable) layout.Dimensions {
	children := []layout.FlexChild{}
	if it.Muted {
		children = append(children, hgap(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return theme.IconMute.Layout(gtx, 12, u.pal.TextMuted)
		}))
	}
	children = append(children, hgap(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		if pin.Clicked(gtx) {
			u.svc.TogglePin(it.ID, it.Kind)
		}
		col := u.pal.TextMuted
		switch {
		case it.Pinned:
			col = u.pal.Accent
		case pin.Hovered():
			col = u.pal.Text
		default:
			col = theme.Alpha(col, 0x59) // opacity .35
		}
		return passClickable(gtx, pin, func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Dp(18)
			gtx.Constraints = layout.Exact(image.Pt(sz, sz))
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return theme.IconPin.Layout(gtx, 13, col)
			})
		})
	}))
	if it.UnreadCount > 0 {
		children = append(children, hgap(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return unreadBadge(gtx, u, it.UnreadCount)
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// unreadBadge is the teal pill with the unread count.
func unreadBadge(gtx layout.Context, u *UI, n int) layout.Dimensions {
	txt := itoa(n)
	gtx.Constraints.Min = image.Point{}
	w := labelWidth(gtx, u.th, txt, 11, font.Bold) + gtx.Dp(10)
	if minW := gtx.Dp(18); w < minW {
		w = minW
	}
	h := gtx.Dp(18)
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			fillRRect(gtx, image.Rect(0, 0, w, h), 999, u.pal.Accent)
			return layout.Dimensions{Size: image.Pt(w, h)}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, u.th, txt, 11, white, font.Bold, 1)
		}),
	)
}

// labelWidth measures a label's pixel width without painting it.
func labelWidth(gtx layout.Context, th *materialTheme, txt string, size unit.Sp, weight font.Weight) int {
	gtx.Constraints.Min = image.Point{}
	rec := op.Record(gtx.Ops)
	d := label(gtx, th, txt, size, color.NRGBA{}, weight, 1)
	rec.Stop()
	return d.Size.X
}

// layoutFooter draws the self profile and status select.
func (s *sidebarState) layoutFooter(gtx layout.Context, u *UI) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			size := gtx.Constraints.Min
			b := max(1, gtx.Dp(1))
			fillRect(gtx, image.Rect(0, 0, size.X, size.Y), u.pal.Header)
			fillRect(gtx, image.Rect(0, 0, size.X-b, b), u.pal.Border)
			return layout.Dimensions{Size: size}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: 10, Bottom: 10, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						av := Avatar{Name: u.self.DisplayName}
						return av.Layout(gtx, u.pal, u.th)
					}),
					hgap(10),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						status := u.settings.StatusText
						if status == "" {
							status = "Available"
						}
						gtx.Constraints.Min.Y = 0
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, u.th, u.self.DisplayName, 15, u.pal.Text, font.Medium, 1)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, u.th, status, 12, u.pal.TextMuted, font.Normal, 1)
							}),
						)
					}),
					hgap(8),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutStatusSelect(gtx, u)
					}),
				)
			})
		}),
	)
}

// layoutStatusSelect draws the status select and, when open, its menu.
func (s *sidebarState) layoutStatusSelect(gtx layout.Context, u *UI) layout.Dimensions {
	if s.statusBtn.Clicked(gtx) {
		s.statusMenu.open = !s.statusMenu.open
		if s.statusMenu.open {
			u.comp.emojiOpen = false
			u.chat.moreOpen = false
		}
	}
	current := u.settings.StatusText
	if !isStatusOption(current) {
		current = "Available"
	}
	dims := layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			r := image.Rect(0, 0, gtx.Constraints.Min.X, gtx.Constraints.Min.Y)
			fillRRect(gtx, r, 6, u.pal.Panel)
			strokeRRect(gtx, r, 6, 1, u.pal.Border)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return s.statusBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 4, Bottom: 4, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, u.th, current, 11, u.pal.TextMuted, font.Normal, 1)
						}),
						hgap(6),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, u.th, "▾", 11, u.pal.TextMuted, font.Normal, 1)
						}),
					)
				})
			})
		}),
	)
	if s.statusMenu.open {
		// Opens upward over the chat list, right-aligned to the select button.
		mw := s.statusMenu.Width
		if mw == 0 {
			mw = 150
		}
		off := op.Offset(image.Pt(dims.Size.X-gtx.Dp(mw), -s.statusMenu.height(gtx, u)-gtx.Dp(4))).Push(gtx.Ops)
		if pick := s.statusMenu.layout(gtx, u, statusOptions, -1); pick >= 0 {
			s.statusMenu.open = false
			u.svc.SetSelfStatus(statusOptions[pick])
			u.settings.StatusText = statusOptions[pick]
		}
		off.Pop()
	}
	return dims
}

func isStatusOption(s string) bool {
	for _, o := range statusOptions {
		if o == s {
			return true
		}
	}
	return false
}

// formatTime formats a unix timestamp as HH:MM, like the web UI's formatTime.
func formatTime(unix int64) string {
	if unix == 0 {
		return ""
	}
	return time.Unix(unix, 0).Local().Format("15:04")
}
