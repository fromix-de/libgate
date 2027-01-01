// Package atomicfile replaces files so that readers and a power failure see
// either the old or the new content, never a part of it.
package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
)

// Write replaces path with mode and makes the change durable. The file
// belongs to the calling account and the group of the directory.
func Write(path string, data []byte, mode os.FileMode) error {
	return WriteOwned(path, data, mode, -1, -1)
}

// WriteOwned is Write for root, with an owner and a group; -1 keeps the
// value the system assigns.
func WriteOwned(path string, data []byte, mode os.FileMode, uid, gid int) error {
	if err := Replace(path, data, mode, uid, gid); err != nil {
		return err
	}
	return SyncDir(filepath.Dir(path))
}

// Replace is WriteOwned without SyncDir, for several files of a directory:
// the caller syncs it once at the end.
func Replace(path string, data []byte, mode os.FileMode, uid, gid int) error {
	// Exclusive creation under a new name never follows a link.
	file, err := os.CreateTemp(filepath.Dir(path), ".gate-*.tmp")
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil && (uid >= 0 || gid >= 0) {
		err = chown(file, uid, gid)
	}
	if err == nil {
		err = errors.Join(file.Chmod(mode), file.Sync())
	}
	if err = errors.Join(err, file.Close()); err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(file.Name()))
	}
	return nil
}
