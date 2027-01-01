//go:build !unix

package rootfile

import "os"

// The helper only runs on Unix systems; these stubs keep the package
// buildable for development on other systems.

// RunningAsRoot reports whether the process runs as root.
func RunningAsRoot() bool { return false }

// Owner returns the user id of a file.
func Owner(os.FileInfo) (int, bool) { return 0, false }

// Group returns the group id of a file.
func Group(os.FileInfo) (int, bool) { return -1, false }

// LookupUID returns the user id of an account.
func LookupUID(string) (int, bool) { return 0, false }

// LookupGID returns the id of the primary group of an account.
func LookupGID(string) (int, bool) { return 0, false }

// Chown changes the owner of path; -1 keeps a value.
func Chown(path string, uid, gid int) error { return nil }
