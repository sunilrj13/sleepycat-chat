//go:build !windows && !darwin

package notify

// PlayCustomSound is only supported natively on Windows and macOS.
func PlayCustomSound(string) bool {
	return false
}
