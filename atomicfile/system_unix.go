//go:build unix

package atomicfile

import (
	"errors"
	"os"
)

func chown(file *os.File, uid, gid int) error { return file.Chown(uid, gid) }

// SyncDir writes the entries of a directory to the disk.
func SyncDir(dir string) error {
	handle, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(handle.Sync(), handle.Close())
}
