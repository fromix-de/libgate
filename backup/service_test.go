package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/product"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/settings/settingstest"
	"github.com/fromix-de/libgate/store"
)

func newTestService(t *testing.T, now *time.Time) *Service {
	t.Helper()
	ctx := context.Background()
	root := filepath.ToSlash(t.TempDir())
	cfg := settingstest.Defaults()
	cfg.Path = path.Join(root, "config.yaml")
	cfg.SettingsFile = path.Join(root, "settings.yaml")
	cfg.UI.Timezone = "UTC"
	if err := os.WriteFile(cfg.Path, []byte("# test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	live, _, err := settingstest.Format.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, filepath.Join(root, "testgate.db"), time.Second, store.Schema{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Service{Info: product.Info{Name: "testGate", Service: "testgate"}, Store: db, Settings: live, Dir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return *now }}
}

func TestRunOncePerNightAndRotate(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	service := newTestService(t, &now)
	values := service.Settings.Common()
	values.Backup = settings.BackupValues{Enabled: true, Time: "02:00", Keep: 3}
	if err := service.Settings.SaveCommon(values, nil); err != nil {
		t.Fatal(err)
	}
	for day := range 5 {
		for _, hour := range []int{3, 4} { // the second run of a night creates nothing
			now = time.Date(2026, 12, 1+day, hour, 0, 0, 0, time.UTC)
			if err := service.Run(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	files, err := service.List()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, file := range files {
		names = append(names, file.Name)
	}
	want := []string{"testgate-backup-20261205-030000.tar.gz", "testgate-backup-20261204-030000.tar.gz", "testgate-backup-20261203-030000.tar.gz"}
	if len(names) != len(want) {
		t.Fatalf("files = %v", names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("files = %v, want %v", names, want)
		}
	}
	if message, err := service.LastError(ctx); err != nil || message != "" {
		t.Fatalf("last error = %q, %v", message, err)
	}
}

func TestRunRecordsFailure(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	service := newTestService(t, &now)
	service.Dir = filepath.Join(service.Dir, "missing")
	if err := service.Run(ctx); err == nil {
		t.Fatal("no error for a missing directory")
	}
	message, err := service.LastError(ctx)
	if err != nil || message == "" {
		t.Fatalf("last error = %q, %v", message, err)
	}
	events, err := service.Store.Q().SystemEvents(ctx, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil || len(events) != 1 || events[0].Kind != store.EventBackup {
		t.Fatalf("events = %v, %v", events, err)
	}
	leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(service.Store.Path()), ".backup-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("snapshot not removed: %v %v", leftovers, err)
	}
	// The failed slot is not retried in the same night.
	now = now.Add(time.Hour)
	if err := service.Run(ctx); err != nil {
		t.Fatalf("second run: %v", err)
	}
}

// TestArchive checks the content and that the copy of the database goes.
func TestArchive(t *testing.T) {
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	service := newTestService(t, &now)
	archive, err := service.NewArchive(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var content bytes.Buffer
	if err := errors.Join(archive.Write(&content), archive.Close()); err != nil {
		t.Fatal(err)
	}
	unzipped, err := gzip.NewReader(&content)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for reader := tar.NewReader(unzipped); ; {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		files[header.Name] = string(data)
	}
	if len(files) != 4 || files["config.yaml"] != "# test\n" || !strings.HasPrefix(files["testgate.db"], "SQLite format 3") ||
		!strings.Contains(files["MANIFEST.txt"], "created: 2026-12-01T03:00:00Z") || files["settings.yaml"] == "" {
		t.Errorf("archive: %.300v", files)
	}
	if err := os.Remove(service.Settings.CommonBase().Path); err != nil {
		t.Fatal(err)
	}
	if _, err := service.NewArchive(t.Context()); err == nil {
		t.Error("archive without config.yaml")
	}
	if left, err := filepath.Glob(filepath.Join(filepath.Dir(service.Store.Path()), ".backup-*")); err != nil || len(left) != 0 {
		t.Errorf("copies left: %v, %v", left, err)
	}
}

func TestRemoveLeftovers(t *testing.T) {
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	service := newTestService(t, &now)
	data := filepath.Dir(service.Store.Path())
	for _, name := range []string{filepath.Join(data, ".backup-1.db"), filepath.Join(service.Dir, ".backup-1.tmp"), filepath.Join(service.Dir, "other")} {
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	service.RemoveLeftovers()
	entries, err := os.ReadDir(service.Dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "other" {
		t.Errorf("backup directory: %v, %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(data, ".backup-1.db")); !os.IsNotExist(err) {
		t.Errorf("copy of the database: %v", err)
	}
	if _, err := os.Stat(service.Store.Path()); err != nil {
		t.Error(err)
	}
}

func TestRunDisabled(t *testing.T) {
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	service := newTestService(t, &now)
	values := service.Settings.Common()
	values.Backup.Enabled = false
	if err := service.Settings.SaveCommon(values, nil); err != nil {
		t.Fatal(err)
	}
	if err := service.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if files, err := service.List(); err != nil || len(files) != 0 {
		t.Fatalf("files = %v, %v", files, err)
	}
}
