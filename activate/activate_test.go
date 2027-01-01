package activate

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

var (
	errRejected     = errors.New("rejected")
	errNotActivated = errors.New("not activated")
	errProgram      = errors.New("program says no")
)

func succeed(context.Context) error { return nil }
func refuse(context.Context) error  { return errProgram }

// newTarget manages main.conf and the *.list files of one directory.
func newTarget(t *testing.T) Target {
	t.Helper()
	dir := filepath.ToSlash(t.TempDir())
	return Target{Files: []string{path.Join(dir, "main.conf")}, Dir: dir, Pattern: regexp.MustCompile(`^[a-z]+\.list$`),
		Rejected: errRejected, NotActivated: errNotActivated}
}

func expectContent(t *testing.T, name, want string) {
	t.Helper()
	content, err := os.ReadFile(name)
	if want == "" {
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s exists: %q, %v", name, content, err)
		}
		return
	}
	if err != nil || string(content) != want {
		t.Errorf("%s = %q, %v; want %q", name, content, err, want)
	}
}

func TestWriterInstallsRemovesAndRestores(t *testing.T) {
	ctx := context.Background()
	target := newTarget(t)
	main, first, second := target.Files[0], path.Join(target.Dir, "first.list"), path.Join(target.Dir, "second.list")
	foreign := path.Join(target.Dir, "notes.txt")
	if err := os.WriteFile(foreign, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := Files{main: []byte("1"), first: []byte("a")}
	if written, err := NewWriter(target, succeed).Apply(ctx, old, succeed); !written || err != nil {
		t.Fatalf("first apply: %v, %v", written, err)
	}
	if written, err := NewWriter(target, refuse).Apply(ctx, old, refuse); written || err != nil {
		t.Errorf("unchanged files ran a command: %v, %v", written, err)
	}

	changed := Files{main: []byte("2"), second: []byte("b")}
	written, err := NewWriter(target, refuse).Apply(ctx, changed, succeed)
	if written || !errors.Is(err, errRejected) || !errors.Is(err, errProgram) {
		t.Errorf("rejected apply: %v, %v", written, err)
	}
	expectContent(t, main, "1")
	expectContent(t, first, "a")
	expectContent(t, second, "")

	written, err = NewWriter(target, succeed).Apply(ctx, changed, refuse)
	if !written || !errors.Is(err, errNotActivated) {
		t.Errorf("failed activation: %v, %v", written, err)
	}
	expectContent(t, main, "2")
	expectContent(t, first, "")
	expectContent(t, second, "b")
	expectContent(t, foreign, "keep")
}

func TestWriterRefusesForeignPaths(t *testing.T) {
	target := newTarget(t)
	for _, name := range []string{path.Join(target.Dir, "notes.txt"), path.Join(target.Dir, "sub/first.list"),
		target.Dir + "/../first.list", "/etc/passwd"} {
		written, err := NewWriter(target, succeed).Apply(context.Background(), Files{name: []byte("x")}, succeed)
		if written || !errors.Is(err, ErrForeignPath) {
			t.Errorf("%s: %v, %v", name, written, err)
		}
	}
}

// database is a transactional int for tests of the Applier.
type database struct {
	value     int
	commitErr error
}

func (d *database) inTx(_ context.Context, fn func(*int) error) error {
	value := d.value
	if err := fn(&value); err != nil {
		return err
	}
	if err := d.commitErr; err != nil {
		d.commitErr = nil
		return err
	}
	d.value = value
	return nil
}

func TestApplierStoresOnlyAcceptedChanges(t *testing.T) {
	ctx := context.Background()
	db := &database{value: 1}
	var installed, failures int
	var installErr error
	applier := NewApplier(Config[*int]{
		InTx: db.inTx,
		Install: func(_ context.Context, value *int) (bool, error) {
			if installErr == nil || errors.Is(installErr, errNotActivated) {
				installed = *value
				return true, installErr
			}
			return false, installErr
		},
		NotActivated: errNotActivated,
		Event:        func(error) string { return "config" },
		Record:       func(context.Context, string, string, time.Time) error { failures++; return nil },
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	set := func(value int) error {
		return applier.Change(ctx, func(stored *int) error { *stored = value; return nil })
	}
	expect := func(step string, stored, files, failed int) {
		t.Helper()
		if db.value != stored || installed != files || failures != failed {
			t.Errorf("%s: stored %d, installed %d, failures %d", step, db.value, installed, failures)
		}
	}

	if err := set(2); err != nil || applier.Status().LastApplied.IsZero() {
		t.Fatalf("change: %v, %+v", err, applier.Status())
	}
	expect("accepted", 2, 2, 0)
	installErr = errRejected
	if err := set(3); !errors.Is(err, errRejected) || applier.Status().LastError == "" {
		t.Errorf("rejected: %v, %+v", err, applier.Status())
	}
	expect("rejected", 2, 2, 1)
	if alarms, err := applier.Alarms(ctx); err != nil || len(alarms) != 1 || alarms[0].Event != "config" || alarms[0].Detail != errRejected.Error() {
		t.Errorf("alarms: %+v, %v", alarms, err)
	}
	installErr = errNotActivated
	if err := set(4); !errors.Is(err, errNotActivated) {
		t.Errorf("not activated: %v", err)
	}
	expect("not activated", 4, 4, 2)
	// The commit fails after the files were written: they go back.
	installErr, db.commitErr = nil, errors.New("disk full")
	if err := set(5); err == nil {
		t.Error("failed commit not reported")
	}
	expect("failed commit", 4, 4, 2)
	if err := applier.Change(ctx, func(*int) error { return errProgram }); !errors.Is(err, errProgram) {
		t.Errorf("failed mutation: %v", err)
	}
	expect("failed mutation", 4, 4, 2)

	// A request that ends during the change does not stop it.
	request, end := context.WithCancel(ctx)
	if err := applier.Change(request, func(stored *int) error { *stored = 6; end(); return nil }); err != nil {
		t.Errorf("closed browser: %v", err)
	}
	expect("closed browser", 6, 6, 2)
	if err := applier.Change(request, func(*int) error { t.Error("change begun"); return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("request already ended: %v", err)
	}
}
