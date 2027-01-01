// Package activate installs generated configuration files of another
// program: written atomically, checked by that program and rolled back when
// it rejects them. An Applier ties this to the database, so that a change is
// only stored when the program accepts the resulting configuration.
package activate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/fromix-de/libgate/atomicfile"
)

// ErrForeignPath is returned for a file outside the Target.
var ErrForeignPath = errors.New("not a managed file")

// Files maps file names (with forward slashes) to their contents.
type Files map[string][]byte

// Target names the files a Writer owns. Other files are never touched.
type Target struct {
	// Files are fixed file names.
	Files []string
	// Dir is an optional directory in which the files matching Pattern are
	// managed; those that are no longer generated are removed.
	Dir     string
	Pattern *regexp.Regexp
	// Rejected and NotActivated are wrapped by the errors of Apply, so that
	// they name the program.
	Rejected     error // the program rejected the files, the old ones are back
	NotActivated error // the files are installed, but the program did not load them
	// Mode is the permission of the written files; zero means 0644. Files
	// that hold secrets use 0640, readable by the group of the directory,
	// which new files inherit on BSD.
	Mode fs.FileMode
}

const defaultFileMode fs.FileMode = 0o644

func (t Target) mode() fs.FileMode {
	if t.Mode == 0 {
		return defaultFileMode
	}
	return t.Mode
}

// Writer installs generated files.
type Writer struct {
	target   Target
	validate func(context.Context) error
}

// NewWriter returns a Writer for target. validate makes the program check
// the installed files.
func NewWriter(target Target, validate func(context.Context) error) *Writer {
	return &Writer{target: target, validate: validate}
}

// Apply installs files and activates them. It returns false without running
// any command when the files on disk already match. When the program rejects
// the new files the previous state is restored.
func (w *Writer) Apply(ctx context.Context, files Files, activate func(context.Context) error) (bool, error) {
	if err := w.checkPaths(files); err != nil {
		return false, err
	}
	previous, err := w.readManaged()
	if err != nil {
		return false, err
	}
	if sameFiles(previous, files) {
		return false, nil
	}
	if err := w.install(files, previous); err != nil {
		return false, errors.Join(err, w.restore(previous, files))
	}
	if err := w.validate(ctx); err != nil {
		if restoreErr := w.restore(previous, files); restoreErr != nil {
			return false, errors.Join(fmt.Errorf("%w: %w", w.target.Rejected, err), restoreErr)
		}
		return false, fmt.Errorf("%w: %w", w.target.Rejected, err)
	}
	if err := activate(ctx); err != nil {
		return true, fmt.Errorf("%w: %w", w.target.NotActivated, err)
	}
	return true, nil
}

// managed reports whether the file name in dir belongs to the target.
func (w *Writer) managed(dir, name string) bool {
	return w.target.Dir != "" && dir == w.target.Dir && w.target.Pattern.MatchString(name)
}

// checkPaths makes sure only the fixed and the managed files are written.
func (w *Writer) checkPaths(files Files) error {
	for name := range files {
		if slices.Contains(w.target.Files, name) {
			continue
		}
		if !w.managed(path.Dir(name), path.Base(name)) {
			return fmt.Errorf("%w: refusing to write %q", ErrForeignPath, name)
		}
	}
	return nil
}

// readManaged returns the current contents of all managed files.
func (w *Writer) readManaged() (Files, error) {
	current := Files{}
	names := slices.Clone(w.target.Files)
	if w.target.Dir != "" {
		entries, err := os.ReadDir(w.target.Dir)
		if err != nil {
			return nil, fmt.Errorf("read directory of managed files: %w", err)
		}
		for _, entry := range entries {
			if entry.Type().IsRegular() && w.managed(w.target.Dir, entry.Name()) {
				names = append(names, path.Join(w.target.Dir, entry.Name()))
			}
		}
	}
	for _, name := range names {
		content, err := os.ReadFile(filepath.FromSlash(name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		current[name] = content
	}
	return current, nil
}

// install writes target and removes managed files that are not part of it.
func (w *Writer) install(target, current Files) error {
	for name, content := range target {
		if err := atomicfile.Replace(filepath.FromSlash(name), content, w.target.mode(), -1, -1); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	for name := range current {
		if _, keep := target[name]; !keep {
			if err := os.Remove(filepath.FromSlash(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("remove %s: %w", name, err)
			}
		}
	}
	return w.syncDirectories()
}

// restore puts previous back after a failed install of attempted.
func (w *Writer) restore(previous, attempted Files) error {
	if err := w.install(previous, attempted); err != nil {
		return fmt.Errorf("restore previous configuration: %w", err)
	}
	return nil
}

func (w *Writer) syncDirectories() error {
	dirs := map[string]bool{}
	for _, name := range w.target.Files {
		dirs[path.Dir(name)] = true
	}
	if w.target.Dir != "" {
		dirs[w.target.Dir] = true
	}
	for dir := range dirs {
		if err := atomicfile.SyncDir(filepath.FromSlash(dir)); err != nil {
			return fmt.Errorf("sync %s: %w", dir, err)
		}
	}
	return nil
}

func sameFiles(a, b Files) bool {
	if len(a) != len(b) {
		return false
	}
	for name, content := range a {
		other, ok := b[name]
		if !ok || !bytes.Equal(content, other) {
			return false
		}
	}
	return true
}
