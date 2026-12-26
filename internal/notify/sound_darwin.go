//go:build darwin

package notify

import (
	"os"
	"os/exec"
)

// PlayCustomSound plays a local audio file asynchronously using macOS afplay.
// Returns true if playback started successfully.
func PlayCustomSound(path string) bool {
	if path == "" {
		return false
	}
	if _, err := os.Stat(path); err != nil {
		return false
	}
	return exec.Command("afplay", path).Start() == nil
}
