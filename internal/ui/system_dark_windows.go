//go:build windows

package ui

import (
	"encoding/binary"
	"syscall"
)

// systemDarkOS is read once at startup: the web UI only re-evaluated the
// "system" theme on reload, so a restart applies a changed OS theme.
var systemDarkOS = detectSystemDark()

// systemDark reports the OS dark-mode preference for the "system" theme.
func systemDark() bool { return systemDarkOS }

// detectSystemDark reads Windows' dark-mode setting directly from the registry
// so startup never spawns reg.exe (which flashes a console window in GUI builds).
func detectSystemDark() bool {
	path, err := syscall.UTF16PtrFromString(`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`)
	if err != nil {
		return false
	}
	var key syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, path, 0, syscall.KEY_QUERY_VALUE, &key); err != nil {
		return false
	}
	defer syscall.RegCloseKey(key)

	name, err := syscall.UTF16PtrFromString("AppsUseLightTheme")
	if err != nil {
		return false
	}
	var typ uint32
	var buf [4]byte
	size := uint32(len(buf))
	if err := syscall.RegQueryValueEx(key, name, nil, &typ, &buf[0], &size); err != nil {
		return false
	}
	// AppsUseLightTheme 0 = dark, 1 = light.
	return typ == syscall.REG_DWORD && size == 4 && binary.LittleEndian.Uint32(buf[:]) == 0
}
