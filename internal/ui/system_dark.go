//go:build !windows

package ui

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// systemDarkOS is read once at startup: the web UI only re-evaluated the
// "system" theme on reload, so a restart applies a changed OS theme.
var systemDarkOS = detectSystemDark()

// systemDark reports the OS dark-mode preference for the "system" theme.
func systemDark() bool { return systemDarkOS }

// detectSystemDark asks the platform for its dark-mode setting.
func detectSystemDark() bool {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("defaults", "read", "-g", "AppleInterfaceStyle").Output()
		return err == nil && strings.Contains(strings.ToLower(string(out)), "dark")
	default:
		// Linux: follow the GTK theme name when it says "dark".
		for _, k := range []string{"GTK_THEME", "QT_QPA_PLATFORMTHEME"} {
			if strings.Contains(strings.ToLower(os.Getenv(k)), "dark") {
				return true
			}
		}
		return false
	}
}
