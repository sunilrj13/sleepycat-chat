//go:build windows

package main

import (
	"sync"
	"syscall"
	"unsafe"
)

const (
	wmNCHitTest     = 0x0084
	wmNCLButtonDown = 0x00A1
	wmNCLButtonUp   = 0x00A2
	wmNCDestroy     = 0x0082
	wmSize          = 0x0005
	wmDPIChanged    = 0x02E0
	wmDropFiles     = 0x0233
	htClient        = 1
	htCaption       = 2
	htMinButton     = 8
	htMaxButton     = 9
	swMinimize      = 6
	swMaximize      = 3
	swRestore       = 9
	gwlStyle        = -16
	gwlpWndProc     = -4
	wsMaximizeBox   = 0x00010000
)

type winRect struct{ left, top, right, bottom int32 }
type winPoint struct{ x, y int32 }

type snapState struct {
	orig  uintptr
	width int32
	dpi   uint32
}

var (
	procSetWindowLongPtrW = modUser32.NewProc("SetWindowLongPtrW")
	procGetWindowLongW    = modUser32.NewProc("GetWindowLongW")
	procCallWindowProcW   = modUser32.NewProc("CallWindowProcW")
	procGetClientRect     = modUser32.NewProc("GetClientRect")
	procScreenToClient    = modUser32.NewProc("ScreenToClient")
	procGetDpiForWindow   = modUser32.NewProc("GetDpiForWindow")
	procIsZoomed          = modUser32.NewProc("IsZoomed")
	procShowWindow        = modUser32.NewProc("ShowWindow")
	procGetWindowTextW    = modUser32.NewProc("GetWindowTextW")

	modShell32          = syscall.NewLazyDLL("shell32.dll")
	procDragAcceptFiles = modShell32.NewProc("DragAcceptFiles")
	procDragQueryFileW  = modShell32.NewProc("DragQueryFileW")
	procDragFinish      = modShell32.NewProc("DragFinish")

	snapMu         sync.RWMutex
	snapStates     = map[uintptr]*snapState{}
	snapCBOnce     sync.Once
	snapCB         uintptr
	dropHandlerMu  sync.RWMutex
	onFilesDropped func([]string)
)

func setDropHandler(fn func([]string)) {
	dropHandlerMu.Lock()
	onFilesDropped = fn
	dropHandlerMu.Unlock()
}

func handleDropFiles(hDrop uintptr) {
	count, _, _ := procDragQueryFileW.Call(hDrop, 0xFFFFFFFF, 0, 0)
	if count == 0 || count > 512 {
		procDragFinish.Call(hDrop)
		return
	}
	paths := make([]string, 0, count)
	for i := uintptr(0); i < count; i++ {
		n, _, _ := procDragQueryFileW.Call(hDrop, i, 0, 0)
		if n == 0 {
			continue
		}
		buf := make([]uint16, n+1)
		procDragQueryFileW.Call(hDrop, i, uintptr(unsafe.Pointer(&buf[0])), n+1)
		p := syscall.UTF16ToString(buf)
		if p != "" {
			paths = append(paths, p)
		}
	}
	procDragFinish.Call(hDrop)

	if len(paths) == 0 {
		return
	}
	dropHandlerMu.RLock()
	fn := onFilesDropped
	dropHandlerMu.RUnlock()
	if fn != nil {
		go fn(paths)
	}
}

func refreshSnapMetrics(hwnd uintptr, st *snapState) {
	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	st.width = rc.right - rc.left
	st.dpi = 96
	if procGetDpiForWindow.Find() == nil {
		if d, _, _ := procGetDpiForWindow.Call(hwnd); d > 0 {
			st.dpi = uint32(d)
		}
	}
}

func snapWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	snapMu.RLock()
	st := snapStates[hwnd]
	snapMu.RUnlock()
	if st == nil || st.orig == 0 {
		return 0
	}
	orig := st.orig

	switch msg {
	case wmSize, wmDPIChanged:
		ret, _, _ := procCallWindowProcW.Call(orig, hwnd, msg, wParam, lParam)
		snapMu.Lock()
		if cur := snapStates[hwnd]; cur != nil {
			refreshSnapMetrics(hwnd, cur)
		}
		snapMu.Unlock()
		return ret

	case wmNCHitTest:
		hit, _, _ := procCallWindowProcW.Call(orig, hwnd, msg, wParam, lParam)
		// Preserve Gio's resize edges/corners; only claim the button rects when
		// Gio considers the point client/caption area.
		if hit != htClient && hit != htCaption {
			return hit
		}
		x := int32(int16(uint16(lParam & 0xffff)))
		y := int32(int16(uint16((lParam >> 16) & 0xffff)))
		pt := winPoint{x: x, y: y}
		procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))

		snapMu.RLock()
		w, dpi := st.width, st.dpi
		snapMu.RUnlock()
		if dpi == 0 {
			dpi = 96
		}
		dp := func(v int32) int32 { return (v*int32(dpi) + 48) / 96 }

		titleH := dp(36)
		btnW := dp(44)
		if pt.y >= 0 && pt.y < titleH {
			// [w-3*btnW, w-2*btnW) = Minimize, [w-2*btnW, w-btnW) = Maximize
			if pt.x >= w-2*btnW && pt.x < w-btnW {
				return htMaxButton
			}
			if pt.x >= w-3*btnW && pt.x < w-2*btnW {
				return htMinButton
			}
		}
		return hit

	case wmNCLButtonDown:
		if wParam == htMaxButton || wParam == htMinButton {
			// Suppress classic non-client button painting while keeping Snap Layouts.
			return 0
		}

	case wmNCLButtonUp:
		if wParam == htMaxButton {
			zoomed, _, _ := procIsZoomed.Call(hwnd)
			if zoomed != 0 {
				procShowWindow.Call(hwnd, swRestore)
			} else {
				procShowWindow.Call(hwnd, swMaximize)
			}
			return 0
		}
		if wParam == htMinButton {
			procShowWindow.Call(hwnd, swMinimize)
			return 0
		}

	case wmDropFiles:
		handleDropFiles(wParam)
		return 0

	case wmNCDestroy:
		snapMu.Lock()
		delete(snapStates, hwnd)
		snapMu.Unlock()
	}

	ret, _, _ := procCallWindowProcW.Call(orig, hwnd, msg, wParam, lParam)
	return ret
}

func installSnapHook(hwnd uintptr) {
	style, _, _ := procGetWindowLongW.Call(hwnd, ^uintptr(15)) // GWL_STYLE = -16
	if style&wsMaximizeBox == 0 {
		return
	}
	var titleBuf [64]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&titleBuf[0])), uintptr(len(titleBuf)))
	if n == 0 || syscall.UTF16ToString(titleBuf[:n]) != "Sleepy Cat Chat" {
		return
	}

	snapCBOnce.Do(func() {
		snapCB = syscall.NewCallback(snapWndProc)
	})

	snapMu.RLock()
	if _, exists := snapStates[hwnd]; exists {
		snapMu.RUnlock()
		return
	}
	snapMu.RUnlock()

	orig, _, _ := procSetWindowLongPtrW.Call(hwnd, ^uintptr(3), snapCB) // GWLP_WNDPROC = -4
	if orig != 0 {
		st := &snapState{orig: orig}
		refreshSnapMetrics(hwnd, st)
		snapMu.Lock()
		snapStates[hwnd] = st
		snapMu.Unlock()
		procDragAcceptFiles.Call(hwnd, 1)
	}
}
