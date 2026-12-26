//go:build !windows && !darwin

package autostart

// SetEnabled is a no-op on unsupported platforms.
func SetEnabled(_ bool) error {
	return nil
}
