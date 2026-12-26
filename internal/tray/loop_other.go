//go:build !darwin

package tray

import (
	"runtime"

	"fyne.io/systray"
)

func startTrayLoop(onReady, onExit func()) {
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		systray.Run(onReady, onExit)
	}()
}

func stopTrayLoop() {
	systray.Quit()
}
