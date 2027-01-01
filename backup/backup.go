// Package backup writes backups of the database and the settings: on
// request as a download and every night into a directory, where the
// oldest ones are deleted.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/product"
)

// Archive is a backup that is ready to be written.
type Archive struct {
	info     product.Info
	created  time.Time
	manifest string
	snapshot string // consistent copy of the database
	files    []archivedFile
}

type archivedFile struct {
	*os.File
	name string // in the archive
}

// nameSuffix follows "<service>-backup-" in the names of backups.
var nameSuffix = regexp.MustCompile(`^\d{8}-\d{6}\.tar\.gz$`)

func namePrefix(info product.Info) string { return info.Service + "-backup-" }

// FileName is the name of the backup with the local time of its creation.
func (a *Archive) FileName(location *time.Location) string {
	return namePrefix(a.info) + a.created.In(location).Format("20060102-150405") + ".tar.gz"
}

// ValidName reports whether name is the name of a backup of info.
func ValidName(info product.Info, name string) bool {
	suffix, found := strings.CutPrefix(name, namePrefix(info))
	return found && nameSuffix.MatchString(suffix)
}

// DatabaseName is the name of the database copy in a backup.
func DatabaseName(info product.Info) string { return info.Service + ".db" }

// snapshotPattern matches the copies of the database next to it.
const snapshotPattern = ".backup-*.db"

// NewArchive copies the database for a backup. The caller closes the archive
// after use.
func (s *Service) NewArchive(ctx context.Context) (*Archive, error) {
	now := s.Now()
	name := strings.Replace(snapshotPattern, "*", strconv.FormatInt(now.UnixNano(), 10), 1)
	config := s.Settings.CommonBase().Path
	a := &Archive{info: s.Info, created: now, snapshot: filepath.Join(filepath.Dir(s.Store.Path()), name),
		manifest: fmt.Sprintf("%s backup\ncreated: %s\nconfig: %s\nsettings: %s\ndatabase: %s\n",
			s.Info.Name, now.UTC().Format(time.RFC3339), config, s.Settings.Path(), s.Store.Path())}
	if err := s.Store.Snapshot(ctx, a.snapshot); err != nil {
		return nil, errors.Join(err, a.Close())
	}
	for _, file := range []struct{ name, path string }{
		{DatabaseName(s.Info), a.snapshot},
		{"config.yaml", config},
		{"settings.yaml", s.Settings.Path()},
	} {
		opened, err := os.Open(file.path)
		if err != nil {
			return nil, errors.Join(err, a.Close())
		}
		a.files = append(a.files, archivedFile{opened, file.name})
	}
	return a, nil
}

// Close removes the copy of the database.
func (a *Archive) Close() error {
	var errs []error
	for _, file := range a.files {
		errs = append(errs, file.Close())
	}
	if err := os.Remove(a.snapshot); err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Write writes a tar.gz with the database copy, config.yaml, settings.yaml
// and a manifest to w.
func (a *Archive) Write(w io.Writer) error {
	zipper := gzip.NewWriter(w)
	archive := tar.NewWriter(zipper)
	if err := a.add(archive, "MANIFEST.txt", int64(len(a.manifest)), strings.NewReader(a.manifest)); err != nil {
		return err
	}
	for _, file := range a.files {
		info, err := file.Stat()
		if err == nil {
			err = a.add(archive, file.name, info.Size(), file)
		}
		if err != nil {
			return fmt.Errorf("back up %s: %w", file.Name(), err)
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return zipper.Close()
}

func (a *Archive) add(archive *tar.Writer, name string, size int64, content io.Reader) error {
	header := &tar.Header{Name: name, Mode: 0o600, Size: size, ModTime: a.created, Typeflag: tar.TypeReg}
	if err := archive.WriteHeader(header); err != nil {
		return err
	}
	_, err := io.CopyN(archive, content, size)
	return err
}
