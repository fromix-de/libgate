package rootfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReplace(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	files := func(text string) []File {
		return []File{{Path: first, Data: []byte(text), Mode: 0o600, UID: -1, GID: -1}, {Path: second, Data: []byte(text), Mode: 0o600, UID: -1, GID: -1}}
	}
	expect := func(path, want string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if want == "" && !errors.Is(err, os.ErrNotExist) || want != "" && string(data) != want {
			t.Errorf("%s: %q, %v, want %q", filepath.Base(path), data, err, want)
		}
	}
	refused := errors.New("refused")
	if err := Replace(files("one"), func() error { return refused }); !errors.Is(err, refused) {
		t.Errorf("error = %v", err)
	}
	expect(first, "")
	expect(second, "")
	if err := Replace(files("one")[:1], nil); err != nil {
		t.Fatal(err)
	}
	// A check that fails brings back the old file and removes the new one.
	if err := Replace(files("two"), func() error { expect(second, "two"); return refused }); !errors.Is(err, refused) {
		t.Errorf("error = %v", err)
	}
	expect(first, "one")
	expect(second, "")
	// So does a file that can not be written.
	broken := append(files("two")[:1], File{Path: filepath.Join(dir, "missing", "file"), Mode: 0o600, UID: -1, GID: -1})
	if err := Replace(broken, nil); err == nil {
		t.Error("write into a missing folder succeeded")
	}
	expect(first, "one")
	if err := Replace(files("two"), nil); err != nil {
		t.Fatal(err)
	}
	expect(first, "two")
	expect(first+BackupSuffix, "one")
	if err := Remove(first, second, filepath.Join(dir, "never")); err != nil {
		t.Error(err)
	}
	expect(first, "")
}

func TestReadLimited(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := ReadLimited(path, 5); err != nil || string(data) != "12345" {
		t.Errorf("%q, %v", data, err)
	}
	if _, err := ReadLimited(path, 4); err == nil {
		t.Error("a file above the limit was read")
	}
	if _, err := ReadLimited(filepath.Dir(path), 100); err == nil {
		t.Error("a folder was read")
	}
	if _, err := ReadLimited(path+".missing", 4); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}
