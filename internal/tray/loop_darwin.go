//go:build darwin

package tray

/*
#include <dispatch/dispatch.h>

extern void pingboxTrayStart(void);
extern void pingboxTrayEnd(void);

static void pingboxScheduleTrayStart(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		pingboxTrayStart();
	});
}

static void pingboxScheduleTrayEnd(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		pingboxTrayEnd();
	});
}
*/
import "C"

import (
	"sync"

	"fyne.io/systray"
)

var (
	darwinTrayMu    sync.Mutex
	darwinTrayStart func()
	darwinTrayEnd   func()
)

//export pingboxTrayStart
func pingboxTrayStart() {
	darwinTrayMu.Lock()
	fn := darwinTrayStart
	darwinTrayMu.Unlock()
	if fn != nil {
		fn()
	}
}

//export pingboxTrayEnd
func pingboxTrayEnd() {
	darwinTrayMu.Lock()
	fn := darwinTrayEnd
	darwinTrayMu.Unlock()
	if fn != nil {
		fn()
	}
}

// startTrayLoop integrates systray with Gio's macOS NSApplication main loop.
func startTrayLoop(onReady, onExit func()) {
	start, end := systray.RunWithExternalLoop(onReady, onExit)
	darwinTrayMu.Lock()
	darwinTrayStart = start
	darwinTrayEnd = end
	darwinTrayMu.Unlock()
	C.pingboxScheduleTrayStart()
}

func stopTrayLoop() {
	C.pingboxScheduleTrayEnd()
}
