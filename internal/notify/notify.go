package notify

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gen2brain/beeep"
)

//go:embed appicon.png
var appIconPNG []byte

const appName = "Sleepy Cat Chat"

var (
	iconOnce sync.Once
	iconPath string
)

func init() {
	beeep.AppName = appName
}

func resolveIconPath() string {
	iconOnce.Do(func() {
		p := filepath.Join(os.TempDir(), "sleepy-cat-chat-icon.png")
		if _, err := os.Stat(p); err != nil {
			if err := os.WriteFile(p, appIconPNG, 0644); err != nil {
				return
			}
		}
		iconPath = p
	})
	return iconPath
}

// Desktop sends a native OS notification using the default system sound when withSound is true.
func Desktop(title, body string, withSound bool) {
	DesktopWithSound(title, body, withSound, "")
}

// DesktopWithSound sends a native OS notification and plays soundPath (WAV) when provided.
// Falls back to the default OS alert sound if soundPath is empty or cannot be played.
func DesktopWithSound(title, body string, withSound bool, soundPath string) {
	icon := resolveIconPath()
	soundPath = strings.TrimSpace(soundPath)
	if withSound && soundPath != "" && PlayCustomSound(soundPath) {
		_ = beeep.Notify(title, body, icon)
		return
	}
	if withSound {
		_ = beeep.Alert(title, body, icon)
		return
	}
	_ = beeep.Notify(title, body, icon)
}

// TestSound plays the selected custom WAV sound, or falls back to the OS alert sound.
func TestSound(soundPath string) {
	soundPath = strings.TrimSpace(soundPath)
	if soundPath != "" && PlayCustomSound(soundPath) {
		return
	}
	_ = beeep.Beep(beeep.DefaultFreq, beeep.DefaultDuration)
}
