// Package logtail follows a growing log file and survives rotation and
// truncation.
package logtail

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"time"
)

// Position identifies a byte offset within one specific file.
type Position struct {
	FileID uint64
	Offset int64
}

// Line is a complete log line together with the position right after it.
type Line struct {
	Text     string
	Position Position
}

// Tailer follows one file.
type Tailer struct {
	Path         string
	PollInterval time.Duration
	MaxLineBytes int
	Logger       *slog.Logger

	quiet time.Duration // instead of rotationQuiet, for tests
}

// rotationQuiet is how long a renamed file must get no more lines before the
// new one is read. Its writer goes on with the old file until it is told to
// open the new one.
const rotationQuiet = 10 * time.Second

// follower holds the state of one open file.
type follower struct {
	file   *os.File
	info   fs.FileInfo
	reader *bufio.Reader
	fileID uint64
	offset int64
	// complete is the offset behind the last complete line.
	complete int64
	partial  []byte
	skip     bool // discarding an over-long line until its end

	rotated  time.Time // when the path was first seen to name another file
	lastRead time.Time
}

// Run emits complete lines to out until ctx is cancelled. Reading resumes at
// start when start refers to the current file; otherwise it starts at the
// beginning, or at the end when startAtEnd is set and no position is known.
// A file that cannot be read is logged and opened again behind the last
// complete line.
func (t *Tailer) Run(ctx context.Context, start Position, startAtEnd bool, out chan<- Line) error {
	var current *follower
	defer func() {
		if current != nil {
			t.closeFollower(current)
		}
	}()
	resume, problem := true, ""
	failed := func(err error) {
		if text := err.Error(); text != problem {
			problem = text
			t.Logger.Warn("reading log file failed, retrying", "path", t.Path, "error", err)
		}
	}
	ticker := time.NewTicker(t.PollInterval)
	defer ticker.Stop()
	for {
		if current == nil {
			opened, err := t.open(start, resume, startAtEnd)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				failed(err)
			}
			if opened != nil {
				current, resume, startAtEnd = opened, false, false
			}
		}
		if current != nil {
			replaced, err := t.drain(ctx, current, out)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				failed(err)
				start, resume = Position{FileID: current.fileID, Offset: current.complete}, true
			} else {
				problem = ""
			}
			if replaced || err != nil {
				t.closeFollower(current)
				current = nil
			}
			if replaced {
				continue
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (t *Tailer) open(start Position, resume, startAtEnd bool) (*follower, error) {
	file, err := os.Open(t.Path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	current := &follower{file: file, info: info, fileID: fileID(info)}
	switch {
	case resume && start.Offset > 0 && start.FileID == current.fileID && start.Offset <= info.Size():
		current.offset = start.Offset
	case resume && start.Offset == 0 && startAtEnd:
		current.offset = info.Size()
	}
	if _, err := file.Seek(current.offset, io.SeekStart); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	current.complete = current.offset
	current.reader = bufio.NewReader(file)
	return current, nil
}

// drain reads all complete lines that are available. It reports whether the
// path now refers to a different file (rotation) or the file was truncated.
func (t *Tailer) drain(ctx context.Context, current *follower, out chan<- Line) (bool, error) {
	for {
		chunk, err := current.reader.ReadSlice('\n')
		if len(chunk) > 0 {
			current.offset += int64(len(chunk))
			current.lastRead = time.Now()
		}
		if emitErr := t.consume(ctx, current, chunk, err == nil, out); emitErr != nil {
			return false, emitErr
		}
		switch {
		case err == nil, errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF):
			return t.replaced(current)
		default:
			return false, fmt.Errorf("read log file: %w", err)
		}
	}
}

// consume appends chunk to the current line and emits it once complete.
func (t *Tailer) consume(ctx context.Context, current *follower, chunk []byte, complete bool, out chan<- Line) error {
	if !current.skip {
		current.partial = append(current.partial, chunk...)
		if len(current.partial) > t.MaxLineBytes {
			t.Logger.Warn("discarding over-long log line", "limit", t.MaxLineBytes)
			current.partial, current.skip = nil, true
		}
	}
	if !complete {
		return nil
	}
	current.complete = current.offset
	text := string(trimNewline(current.partial))
	skipped := current.skip
	current.partial, current.skip = current.partial[:0], false
	if skipped || text == "" {
		return nil
	}
	select {
	case out <- Line{Text: text, Position: Position{FileID: current.fileID, Offset: current.offset}}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// replaced reports whether the path was rotated away and its writer has left
// the old file, or whether the file was truncated.
func (t *Tailer) replaced(current *follower) (bool, error) {
	pathInfo, err := os.Stat(t.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat log file: %w", err)
	}
	if !os.SameFile(current.info, pathInfo) {
		if current.rotated.IsZero() {
			t.Logger.Info("log file rotated", "path", t.Path)
			current.rotated = time.Now()
		}
		quiet := t.quiet
		if quiet == 0 {
			quiet = rotationQuiet
		}
		return time.Since(current.rotated) >= quiet && time.Since(current.lastRead) >= quiet, nil
	}
	if pathInfo.Size() < current.offset {
		t.Logger.Info("log file truncated", "path", t.Path)
		return true, nil
	}
	return false, nil
}

func (t *Tailer) closeFollower(current *follower) {
	if err := current.file.Close(); err != nil {
		t.Logger.Warn("closing log file failed", "error", err)
	}
}

func trimNewline(line []byte) []byte {
	for len(line) > 0 && (line[len(line)-1] == '\n' || line[len(line)-1] == '\r') {
		line = line[:len(line)-1]
	}
	return line
}
