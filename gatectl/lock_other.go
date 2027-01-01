//go:build !unix

package gatectl

import "time"

// LockDir does nothing on systems without gatectl, used for development.
func LockDir(string, time.Duration) (func(), error) { return func() {}, nil }
