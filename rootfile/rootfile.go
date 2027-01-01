// Package rootfile contains what a helper needs that runs as root through
// doas: reading files of other accounts, installing keys and certificates
// with a way back, and running programs.
package rootfile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/fromix-de/libgate/atomicfile"
	"github.com/fromix-de/libgate/doas"
)

// OpenRegular opens a regular file for reading and returns what it is. The
// folder may belong to an unprivileged account: a link is refused, and a FIFO
// put there does not make root wait.
func OpenRegular(path string) (*os.File, os.FileInfo, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|Nonblock|noFollow, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file", path)
	}
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, info, nil
}

// ReadLimited reads a regular file of at most limit bytes.
func ReadLimited(path string, limit int64) ([]byte, error) {
	file, _, err := OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, limit)
	}
	return data, nil
}

// File is a file to install. UID and GID are -1 in a process without
// privileges: the system then assigns them.
type File struct {
	Path     string
	Data     []byte
	Mode     os.FileMode
	UID, GID int
}

// BackupSuffix marks the previous version of a replaced file.
const BackupSuffix = ".bak"

// Replace installs files in the given order and calls check afterwards, if
// there is one. Existing files are kept as <file>.bak with their owner and
// mode. If a file can not be written or check fails, the previous state is
// put back.
func Replace(files []File, check func() error) error {
	previous := make([]*File, len(files))
	for i, file := range files {
		var err error
		if previous[i], err = backup(file); err != nil {
			return err
		}
	}
	for i, file := range files {
		if err := file.write(); err != nil {
			return errors.Join(err, restore(files[:i], previous))
		}
	}
	if check == nil {
		return nil
	}
	if err := check(); err != nil {
		return errors.Join(err, restore(files, previous))
	}
	return nil
}

func (f File) write() error { return atomicfile.WriteOwned(f.Path, f.Data, f.Mode, f.UID, f.GID) }

// backup copies the existing file at the path of file and returns it, or nil
// when there is none.
func backup(file File) (*File, error) {
	info, err := os.Stat(file.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	old := File{Path: file.Path, Mode: info.Mode().Perm(), UID: -1, GID: -1}
	if file.UID >= 0 || file.GID >= 0 {
		old.UID, _ = Owner(info)
		old.GID, _ = Group(info)
	}
	if old.Data, err = os.ReadFile(file.Path); err != nil {
		return nil, err
	}
	kept := old
	kept.Path += BackupSuffix
	return &old, kept.write()
}

// restore puts the previous version of files back and removes those that did
// not exist.
func restore(files []File, previous []*File) error {
	var errs []error
	for i, file := range files {
		if previous[i] == nil {
			errs = append(errs, os.Remove(file.Path))
		} else {
			errs = append(errs, previous[i].write())
		}
	}
	return errors.Join(errs...)
}

// Remove removes files; a missing one is no error.
func Remove(paths ...string) error {
	var errs []error
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ChownTree changes the owner of root and everything below it.
func ChownTree(root string, uid, gid int) error {
	return filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return Chown(path, uid, gid)
	})
}

// Run executes a program with a fixed search path. An error contains the
// start of its output.
func Run(ctx context.Context, name string, args ...string) error {
	command := exec.CommandContext(ctx, name, args...)
	command.Env = []string{"PATH=/bin:/sbin:/usr/bin:/usr/sbin:/usr/local/bin:/usr/local/sbin"}
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s %s: %w: %s", filepath.Base(name), strings.Join(args, " "), err, doas.Excerpt(output.String()))
	}
	return nil
}
