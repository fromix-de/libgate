//go:build !unix

package rootfile

const (
	// Nonblock has no meaning on other systems.
	Nonblock = 0
	noFollow = 0
)
