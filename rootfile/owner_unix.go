//go:build unix

package rootfile

import (
	"os"
	"os/user"
	"strconv"
	"syscall"
)

// RunningAsRoot reports whether the process runs as root.
func RunningAsRoot() bool { return os.Geteuid() == 0 }

// Owner returns the user id of a file.
func Owner(info os.FileInfo) (int, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(stat.Uid), true
}

// Group returns the group id of a file.
func Group(info os.FileInfo) (int, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return -1, false
	}
	return int(stat.Gid), true
}

// LookupUID returns the user id of an account.
func LookupUID(name string) (int, bool) {
	account, err := user.Lookup(name)
	if err != nil {
		return 0, false
	}
	uid, err := strconv.Atoi(account.Uid)
	return uid, err == nil
}

// LookupGID returns the id of the primary group of an account.
func LookupGID(name string) (int, bool) {
	account, err := user.Lookup(name)
	if err != nil {
		return 0, false
	}
	gid, err := strconv.Atoi(account.Gid)
	return gid, err == nil
}

// Chown changes the owner of path; -1 keeps a value.
func Chown(path string, uid, gid int) error { return os.Chown(path, uid, gid) }
