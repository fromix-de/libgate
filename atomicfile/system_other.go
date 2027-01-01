//go:build !unix

package atomicfile

import "os"

// Host-side tests only: no owners and no durable directories.
func chown(*os.File, int, int) error { return nil }

// SyncDir does nothing here.
func SyncDir(string) error { return nil }
