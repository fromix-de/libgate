package activate

import (
	"context"
	"os"
	"path"
	"runtime"
	"testing"
)

func TestWriterMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes are not kept on Windows")
	}
	for _, tc := range []struct {
		mode, want os.FileMode
	}{{0, 0o644}, {0o640, 0o640}} {
		target := newTarget(t)
		target.Mode = tc.mode
		main := target.Files[0]
		list := path.Join(target.Dir, "first.list")
		if _, err := NewWriter(target, succeed).Apply(context.Background(), Files{main: []byte("1"), list: []byte("a")}, succeed); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{main, list} {
			info, err := os.Stat(name)
			if err != nil || info.Mode().Perm() != tc.want {
				t.Errorf("mode %v: %s has %v, %v; want %v", tc.mode, name, info.Mode().Perm(), err, tc.want)
			}
		}
	}
}
