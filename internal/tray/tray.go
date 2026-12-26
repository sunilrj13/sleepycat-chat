package tray

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"fmt"
	"runtime"
	"sync"
	"time"

	"fyne.io/systray"
)

//go:embed icon.png
var IconPNG []byte

//go:embed unread.png
var UnreadPNG []byte

var (
	IconICO   = wrapPNGAsICO(IconPNG, 32)
	UnreadICO = wrapPNGAsICO(UnreadPNG, 32)
)

// RenderUnreadIcon returns the excited-cat icon for unread messages.
func RenderUnreadIcon(unread int) ([]byte, []byte) {
	if unread <= 0 {
		return IconPNG, IconICO
	}
	return UnreadPNG, UnreadICO
}

func wrapPNGAsICO(pngData []byte, dim uint8) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	buf.WriteByte(dim)
	buf.WriteByte(dim)
	buf.WriteByte(0)
	buf.WriteByte(0)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(pngData)))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(22))
	buf.Write(pngData)
	return buf.Bytes()
}

func FormatTooltip(unread int) string {
	if unread <= 0 {
		return "Sleepy Cat Chat"
	}
	return fmt.Sprintf("Sleepy Cat Chat (%d unread)", unread)
}

// Setup alternates the sleepy and excited cat icons while unread messages exist.
// The ticker is created only during the unread state and is stopped when all are read.
func Setup(onOpen func(), onQuit func()) (start func(), end func(), setUnread func(int)) {
	var mu sync.Mutex
	ready := false
	unreadCount := 0
	var stopAnimation chan struct{}

	setIcon := func(unread bool) {
		p, ico := RenderUnreadIcon(0)
		if unread {
			p, ico = UnreadPNG, UnreadICO
		}
		if runtime.GOOS == "windows" {
			systray.SetIcon(ico)
		} else {
			systray.SetIcon(p)
		}
	}

	startAnimation := func() {
		if stopAnimation != nil {
			return
		}
		stop := make(chan struct{})
		stopAnimation = stop
		go func() {
			ticker := time.NewTicker(1000 * time.Millisecond)
			defer ticker.Stop()
			showUnread := true
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					mu.Lock()
					active := ready && unreadCount > 0 && stopAnimation == stop
					mu.Unlock()
					if !active {
						return
					}
					showUnread = !showUnread
					setIcon(showUnread)
				}
			}
		}()
	}

	var startOnce, endOnce sync.Once
	onReady := func() {
			setIcon(false)
			systray.SetTooltip(FormatTooltip(0))
			systray.SetOnTapped(func() {
				if onOpen != nil {
					onOpen()
				}
			})
			mOpen := systray.AddMenuItem("Open Sleepy Cat Chat", "Show messenger window")
			systray.AddSeparator()
			mQuit := systray.AddMenuItem("Quit", "Exit Sleepy Cat Chat completely")

			mu.Lock()
			ready = true
			initialUnread := unreadCount
			if initialUnread > 0 {
				startAnimation()
			}
			mu.Unlock()
			if initialUnread > 0 {
				systray.SetTooltip(FormatTooltip(initialUnread))
				setIcon(true)
			}

			go func() {
				for {
					select {
					case <-mOpen.ClickedCh:
						if onOpen != nil {
							onOpen()
						}
					case <-mQuit.ClickedCh:
						if onQuit != nil {
							onQuit()
						}
						return
					}
				}
			}()
		}
	onExit := func() {
		mu.Lock()
			if stopAnimation != nil {
				close(stopAnimation)
				stopAnimation = nil
			}
			ready = false
			mu.Unlock()
	}

	startFn := func() {
		startOnce.Do(func() {
			startTrayLoop(onReady, onExit)
		})
	}
	endFn := func() {
		endOnce.Do(func() {
			stopTrayLoop()
		})
	}

	setUnreadFn := func(count int) {
		if count < 0 {
			count = 0
		}
		mu.Lock()
		unreadCount = count
		isReady := ready
		if isReady {
			if count > 0 {
				startAnimation()
			} else if stopAnimation != nil {
				close(stopAnimation)
				stopAnimation = nil
			}
		}
		mu.Unlock()
		if !isReady {
			return
		}
		systray.SetTooltip(FormatTooltip(count))
		if count > 0 {
			setIcon(true)
		} else {
			setIcon(false)
		}
		if runtime.GOOS == "darwin" {
			if count > 0 {
				systray.SetTitle(fmt.Sprintf("%d", count))
			} else {
				systray.SetTitle("")
			}
		}
	}

	return startFn, endFn, setUnreadFn
}
