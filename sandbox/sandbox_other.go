//go:build !openbsd

package sandbox

// Apply does nothing on operating systems without pledge and unveil.
func Apply([]Path, string) error { return nil }

// Supported reports whether Apply restricts the process.
func Supported() bool { return false }
