package backup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/fromix-de/libgate/alarm"
	"github.com/fromix-de/libgate/atomicfile"
	"github.com/fromix-de/libgate/product"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
)

// Keys in the meta table.
const (
	metaLastRun = "backup.last_run" // time of day slot of the last nightly backup, unix seconds
	metaError   = "backup.error"    // error of the last nightly backup, empty after a success
)

// Service creates the nightly backup and deletes the oldest ones.
type Service struct {
	Info     product.Info
	Store    *store.Store
	Settings settings.Store
	Dir      string // directory of the nightly backups
	Logger   *slog.Logger
	Now      func() time.Time
}

// File is a backup in the directory.
type File struct {
	Name    string
	Size    int64
	Created time.Time
}

// Run creates the backup of the most recent time slot unless it exists.
// A slot counts as done also after a failure; the next attempt is the next
// night, so that a full disk does not cause an attempt every minute.
func (s *Service) Run(ctx context.Context) error {
	values := s.Settings.Common().Backup
	if !values.Enabled {
		return nil
	}
	slot, err := settings.LastSlot(s.Now(), values.Time, s.Settings.Location())
	if err != nil {
		return err
	}
	q := s.Store.Q()
	last, err := lastRun(ctx, q)
	if err != nil || !last.Before(slot) {
		return err
	}
	if err := q.SetMeta(ctx, metaLastRun, strconv.FormatInt(slot.Unix(), 10)); err != nil {
		return err
	}
	name, err := s.create(ctx)
	if err == nil {
		err = s.rotate(values.Keep)
	}
	return s.record(ctx, q, name, err)
}

// LastError returns the error of the last nightly backup; empty after a
// success.
func (s *Service) LastError(ctx context.Context) (string, error) {
	value, err := s.Store.Q().GetMeta(ctx, metaError)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return value, err
}

// Alarms returns the alarm of a failed nightly backup.
func (s *Service) Alarms(ctx context.Context) ([]alarm.Alarm, error) {
	text, err := s.LastError(ctx)
	if text == "" || err != nil {
		return nil, err
	}
	return []alarm.Alarm{{Event: store.EventBackup, Detail: text}}, nil
}

// List returns the backups in the directory, the newest first.
func (s *Service) List() ([]File, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, fmt.Errorf("backup directory: %w", err)
	}
	var files []File
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !ValidName(s.Info, entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		files = append(files, File{Name: entry.Name(), Size: info.Size(), Created: info.ModTime()})
	}
	slices.SortFunc(files, func(a, b File) int {
		return cmp.Or(b.Created.Compare(a.Created), cmp.Compare(b.Name, a.Name))
	})
	return files, nil
}

// Open opens the backup name for reading.
func (s *Service) Open(name string) (*os.File, error) {
	if !ValidName(s.Info, name) {
		return nil, os.ErrNotExist
	}
	return os.Open(filepath.Join(s.Dir, name))
}

// create writes the backup into a temporary file and renames it, so that
// an interrupted backup never appears as a complete one.
func (s *Service) create(ctx context.Context) (string, error) {
	archive, err := s.NewArchive(ctx)
	if err != nil {
		return "", err
	}
	defer archive.Close()
	temp, err := os.CreateTemp(s.Dir, tempPattern)
	if err != nil {
		return "", fmt.Errorf("backup directory: %w", err)
	}
	defer os.Remove(temp.Name()) // fails harmlessly after the rename
	err = archive.Write(temp)
	if err == nil {
		err = temp.Sync()
	}
	if err = errors.Join(err, temp.Close()); err != nil {
		return "", err
	}
	name := archive.FileName(s.Settings.Location())
	if err := os.Rename(temp.Name(), filepath.Join(s.Dir, name)); err != nil {
		return "", err
	}
	return name, atomicfile.SyncDir(s.Dir)
}

// tempPattern matches unfinished backups in the directory.
const tempPattern = ".backup-*.tmp"

// RemoveLeftovers deletes the files of backups that a crash interrupted. It
// must run before the first backup.
func (s *Service) RemoveLeftovers() {
	for _, pattern := range []string{filepath.Join(filepath.Dir(s.Store.Path()), snapshotPattern), filepath.Join(s.Dir, tempPattern)} {
		files, err := filepath.Glob(pattern)
		for _, file := range files {
			err = errors.Join(err, os.Remove(file))
		}
		if err != nil {
			s.Logger.Warn("unfinished backup not removed", "error", err)
		}
	}
}

// rotate deletes the oldest backups beyond keep.
func (s *Service) rotate(keep int) error {
	files, err := s.List()
	if err != nil || len(files) <= keep {
		return err
	}
	var errs []error
	for _, file := range files[keep:] {
		errs = append(errs, os.Remove(filepath.Join(s.Dir, file.Name)))
	}
	return errors.Join(errs...)
}

// record keeps the outcome for the settings page, the audit log and, after
// a failure, the system events of the daily summary.
func (s *Service) record(ctx context.Context, q store.Queries, name string, backupErr error) error {
	action, details, message := "backup.create", name, ""
	if backupErr != nil {
		action, details, message = "backup.failed", backupErr.Error(), backupErr.Error()
	}
	if err := q.AddAudit(ctx, store.AuditEntry{Time: s.Now(), Username: store.SystemUser, Action: action, Details: details}); err != nil {
		s.Logger.Error("audit failed", "action", action, "error", err)
	}
	errs := []error{backupErr, q.SetMeta(ctx, metaError, message)}
	if backupErr != nil {
		errs = append(errs, q.RecordSystemEvent(ctx, store.EventBackup, backupErr.Error(), s.Now()))
	}
	return errors.Join(errs...)
}

func lastRun(ctx context.Context, q store.Queries) (time.Time, error) {
	text, err := q.GetMeta(ctx, metaLastRun)
	if errors.Is(err, store.ErrNotFound) || (err == nil && text == "") {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	seconds, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("meta %s: %w", metaLastRun, err)
	}
	return time.Unix(seconds, 0), nil
}
