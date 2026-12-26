//go:build windows

package ui

import "syscall"

var (
	memKernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentProcess        = memKernel32.NewProc("GetCurrentProcess")
	procSetProcessWorkingSetSize = memKernel32.NewProc("SetProcessWorkingSetSize")
)

// trimOSWorkingSet hints Windows to release cold working-set pages while idle
// (e.g. minimized or hidden in the tray).
func trimOSWorkingSet() {
	h, _, _ := procGetCurrentProcess.Call()
	if h == 0 {
		return
	}
	max := ^uintptr(0)
	_, _, _ = procSetProcessWorkingSetSize.Call(h, max, max)
}
