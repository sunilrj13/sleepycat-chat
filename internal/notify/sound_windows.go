//go:build windows

package notify

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	winmm          = syscall.NewLazyDLL("winmm.dll")
	procPlaySoundW = winmm.NewProc("PlaySoundW")
)

const (
	sndAsync     = 0x0001
	sndNoDefault = 0x0002
	sndFilename  = 0x00020000
)

// PlayCustomSound plays a local WAV file asynchronously via Win32 PlaySoundW.
// Returns true if playback started successfully.
func PlayCustomSound(path string) bool {
	if path == "" {
		return false
	}
	if _, err := os.Stat(path); err != nil {
		return false
	}
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	ret, _, _ := procPlaySoundW.Call(
		uintptr(unsafe.Pointer(p)),
		0,
		sndFilename|sndAsync|sndNoDefault,
	)
	return ret != 0
}
