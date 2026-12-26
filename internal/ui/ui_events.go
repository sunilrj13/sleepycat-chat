package ui

import (
	"strings"

	"gioui.org/op/paint"

	"lanmsg/internal/app"
	"lanmsg/internal/transfer"
)

// Service and UI events are translated into state changes in this file.
// Rendering stays isolated from event payload handling.

func evField(data any, k string) string {
	switch m := data.(type) {
	case map[string]string:
		return m[k]
	case map[string]any:
		v, _ := m[k].(string)
		return v
	}
	return ""
}

func evBool(data any, k string) bool {
	switch m := data.(type) {
	case map[string]any:
		v, _ := m[k].(bool)
		return v
	case map[string]string:
		return m[k] == "true"
	}
	return false
}

func (u *UI) applyEvent(ev string, data any) {
	switch ev {
	case "peer:updated":
		if items, ok := data.([]app.SidebarItem); ok && items != nil {
			u.setItems(items)
		}
	case "message:new":
		if mv, ok := data.(app.MessageView); ok {
			if !mv.IsOutgoing {
				delete(u.comp.typing, mv.ChatID)
			}
			if mv.ChatID == u.activeID {
				u.chat.append(u, mv)
				if !mv.IsOutgoing {
					u.svc.MarkAsRead(u.activeID)
				}
			}
		}
	case "message:status":
		if evField(data, "chat_id") == u.activeID {
			if id, st := evField(data, "id"), evField(data, "status"); id != "" && st != "" {
				if u.chat.updateMessageStatus(id, st) {
					return
				}
			}
			if tid, lp := evField(data, "transfer_id"), evField(data, "local_path"); tid != "" && lp != "" {
				if u.chat.updateTransferPath(tid, lp) {
					return
				}
			}
			u.chat.reload(u)
		}
	case "typing:update":
		if id := evField(data, "chat_id"); id != "" {
			if evBool(data, "is_typing") {
				u.comp.typing[id] = true
			} else {
				delete(u.comp.typing, id)
			}
		}
	case "ui:typing-stop":
		if seq, ok := data.(uint64); ok && seq == u.comp.typingSeq {
			u.comp.stopTyping(u)
		}
	case "ui:dir":
		if p, ok := data.(string); ok && p != "" {
			u.modal.setDir.Editor.SetText(p)
		}
	case "ui:sound-path":
		if p, ok := data.(string); ok && p != "" {
			u.modal.setSoundPath.Editor.SetText(p)
		}
	case "transfer:progress":
		if p, ok := data.(transfer.ProgressEvent); ok {
			if p.Status == "done" || p.Status == "failed" || p.Status == "canceled" {
				delete(u.chat.progress, p.TransferID)
			} else {
				u.chat.progress[p.TransferID] = p
			}
		}
	case "notify:toast":
		if t, ok := data.(app.ToastEvent); ok {
			u.toast(t.Kind, t.Title, t.Body)
		}
	case "window:shown":
		if items, err := u.svc.GetSidebarItems(); err == nil {
			u.setItems(items)
		}
		if u.activeID != "" {
			u.chat.loadFirstPage(u)
			u.svc.MarkAsRead(u.activeID)
		}
	// Events produced by the native interface itself (file pickers, paste).
	case "ui:picked":
		if paths, ok := data.([]string); ok {
			u.comp.addPathsAsync(paths, u.Post)
		}
	case "ui:dropped":
		if paths, ok := data.([]string); ok && len(paths) > 0 {
			if u.activeID == "" {
				u.toast("queued", "Select a chat", "Open a chat before dropping files")
			} else {
				u.comp.addPathsAsync(paths, u.Post)
			}
		}
	case "ui:picked-folder":
		if p, ok := data.(string); ok && p != "" {
			u.comp.addPathsAsync([]string{p}, u.Post)
		}
	case "ui:pending-thumb":
		if pt, ok := data.(pendingThumb); ok && pt.Thumb != nil {
			for i := range u.comp.pending {
				if u.comp.pending[i].att.Path == pt.Path {
					u.comp.pending[i].att.Thumb = pt.Thumb
					u.comp.pending[i].att.ThumbOp = paint.NewImageOp(toRGBA(pt.Thumb))
				}
			}
		}
	case "ui:pasted-image":
		if att, ok := data.(PendingAttachment); ok {
			u.comp.addPending(att)
		}
	case "ui:pasted-text":
		if s, ok := data.(string); ok && s != "" {
			s = strings.ReplaceAll(s, "\r\n", "\n")
			u.comp.justPasted = true
			u.comp.focusPending = true
			u.comp.editor.Editor.Insert(s)
			u.comp.startTyping(u)
		}
	case "ui:pick-error":
		if err, ok := data.(error); ok && err != nil {
			u.toast("error", "File picker", err.Error())
		}
	case "ui:media":
		if d, ok := data.(decodedImage); ok {
			u.media.Put(d)
		}
	}
}
