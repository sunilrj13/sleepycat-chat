//go:build windows

package main

import (
	"os"
	"sync"
	"syscall"
	"unsafe"
)

const (
	imageIcon       = 1
	wmSetIcon       = 0x0080
	iconSmall       = 0
	iconBig         = 1
	lrShared        = 0x00008000
	smtoAbortIfHung = 0x0002
)

var (
	modKernel32             = syscall.NewLazyDLL("kernel32.dll")
	modUser32               = syscall.NewLazyDLL("user32.dll")
	procGetModuleHandle     = modKernel32.NewProc("GetModuleHandleW")
	procEnumWindows         = modUser32.NewProc("EnumWindows")
	procGetWindowThreadPID  = modUser32.NewProc("GetWindowThreadProcessId")
	procLoadImageW          = modUser32.NewProc("LoadImageW")
	procSendMessageTimeoutW = modUser32.NewProc("SendMessageTimeoutW")

	enumWinOnce  sync.Once
	enumWinCB    uintptr
	iconPID      uint32
	iconSmallH   uintptr
	iconBigH     uintptr
)

func applyWindowIcons(_ string) {
	// Run off Gio's ViewEvent delivery path: Gio blocks its Win32 thread until
	// ViewEvent returns before entering runLoop(), so a synchronous SendMessage
	// here would deadlock the window on startup.
	go func() {
		hInst, _, _ := procGetModuleHandle.Call(0)
		hSmall, _, _ := procLoadImageW.Call(hInst, uintptr(3), imageIcon, 16, 16, lrShared)
		hBig, _, _ := procLoadImageW.Call(hInst, uintptr(3), imageIcon, 48, 48, lrShared)
		if hSmall == 0 && hBig == 0 {
			return
		}

		iconPID = uint32(os.Getpid())
		iconSmallH = hSmall
		iconBigH = hBig
		enumWinOnce.Do(func() {
			enumWinCB = syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
				var pid uint32
				procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
				if pid == iconPID {
					var res uintptr
					if iconSmallH != 0 {
						procSendMessageTimeoutW.Call(hwnd, wmSetIcon, iconSmall, iconSmallH, smtoAbortIfHung, 1000, uintptr(unsafe.Pointer(&res)))
					}
					if iconBigH != 0 {
						procSendMessageTimeoutW.Call(hwnd, wmSetIcon, iconBig, iconBigH, smtoAbortIfHung, 1000, uintptr(unsafe.Pointer(&res)))
					}
					installSnapHook(hwnd)
				}
				return 1
			})
		})
		procEnumWindows.Call(enumWinCB, 0)
	}()
}
