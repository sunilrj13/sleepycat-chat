// Command pingbox is Sleepy Cat Chat's pure-Go native desktop app (Gio UI).
package main

import (
	"context"
	"log"
	"os"
	"runtime/debug"

	"lanmsg/internal/app"
	"lanmsg/internal/config"
	"lanmsg/internal/tray"
	"lanmsg/internal/ui"
)

func main() {
	debug.SetGCPercent(100)
	debug.SetMemoryLimit(192 << 20)
	dataDir, err := config.DefaultDataDir()
	if err != nil {
		log.Fatalf("data dir: %v", err)
	}

	var shell *ui.Shell
	svc, svcErr := app.NewService(dataDir, func(ev string, data any) {
		if shell != nil {
			shell.NotifyEvent(ev, data)
		}
	})
	if svcErr != nil {
		log.Fatalf("service: %v", svcErr)
	}
	shell = ui.NewShell(svc, dataDir)
	trayStart, trayEnd, setUnread := tray.Setup(shell.Show, shell.Quit)
	shell.SetTrayEnd(trayEnd)
	svc.SetUnreadCallback(setUnread)
	svc.SetFilePickers(ui.PickFiles, ui.PickFolder)
	ui.InitClipboard()

	// A second launch brings the running instance to the front.
	release, alreadyRunning, err := ui.AcquireSingleInstance(dataDir, shell.Show)
	if err != nil {
		log.Printf("single instance: %v", err)
	}
	if alreadyRunning {
		os.Exit(0)
	}
	shell.SetRelease(release)

	trayStart()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.Start(ctx); err != nil {
		log.Fatalf("start: %v", err)
	}
	setDropHandler(func(paths []string) {
		shell.NotifyEvent("ui:dropped", paths)
	})
	shell.SetWindowIconHook(func() { applyWindowIcons("Sleepy Cat Chat") })
	shell.Run()
}
