//go:build darwin

package autostart

import (
	"errors"
	"os"
	"path/filepath"
)

// SetEnabled enables or disables launching Sleepy Cat Chat via macOS LaunchAgents.
func SetEnabled(enabled bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	plistPath := filepath.Join(home, "Library", "LaunchAgents", darwinLabel+".plist")
	if !enabled {
		err := os.Remove(plistPath)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(plistPath, []byte(buildLaunchAgentPlist(darwinLabel, exe)), 0o644)
}
