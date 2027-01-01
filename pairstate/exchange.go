package pairstate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/fromix-de/libgate/atomicfile"
	"github.com/fromix-de/libgate/rootfile"
	"github.com/fromix-de/libgate/store"
)

// Files of the exchange directory. gatectl creates the directory when the
// node is paired; without it nothing is exchanged. It belongs to the product
// service (mode 0700), because the files contain password hashes.
const (
	StateFile   = "state.json"   // written by the service: the current Document
	RequestFile = "request.json" // written by gatectl: a Request
	ResultFile  = "result.json"  // written by the service: the Result
)

// Interval is how often the service looks for changes and requests.
const Interval = 5 * time.Second

// ActionAdopt is the audit action of an adopted state.
const ActionAdopt = "pair.adopt"

const (
	metaState = "pair.state"
)

// ErrLocalChanged is returned when the local state is no longer the one the
// request replaces.
var ErrLocalChanged = errors.New("the local state has changed since the comparison")

// Status returns the state of the pair, nil without one. A status that cannot
// be read counts as one that is no longer reported.
func (x *Exchange) Status() *Status {
	s, err := ReadStatus(x.Dir)
	if err != nil {
		x.Logger.Error("status of the pair not readable", "error", err)
		return &Status{Paired: true}
	}
	return s
}

// Request asks the service to adopt the state of the partner.
type Request struct {
	// Replaces is the checksum of the local state that was compared. The
	// request is refused if the local state has changed since.
	Replaces string   `json:"replaces"`
	State    Document `json:"state"`
}

// Result answers a Request.
type Result struct {
	Checksum string    `json:"checksum"` // of the requested state
	Adopted  bool      `json:"adopted"`
	Error    string    `json:"error,omitempty"` // also set for an adopted state the program did not load
	At       time.Time `json:"at"`
}

// Product is the part of the exchange that knows the content.
type Product interface {
	// Hold runs fn while the product applies no change.
	Hold(fn func() error) error
	// Export returns the shared content visible to q. Equal states give
	// equal bytes.
	Export(ctx context.Context, q store.Queries, now time.Time) (json.RawMessage, error)
	// Settle returns content without entries that have expired at now. Both
	// nodes remove them on their own, so this is not a change.
	Settle(content json.RawMessage, now time.Time) (json.RawMessage, error)
	// Adopt replaces the shared state with content, completely or not at
	// all. It calls within in the same transaction before it changes
	// anything. An error with adopted set means that the state is stored,
	// but the program did not load it.
	Adopt(ctx context.Context, content json.RawMessage, now time.Time, within func(store.Queries) error) (adopted bool, err error)
}

// Exchange keeps the chain of documents and serves the exchange directory.
type Exchange struct {
	Dir     string
	Name    string // name of the product
	Version string // version of the product
	Store   *store.Store
	Product Product
	Logger  *slog.Logger
	Now     func() time.Time
}

// Run writes the current state and answers a waiting request.
func (e *Exchange) Run(ctx context.Context) error {
	switch info, err := os.Lstat(e.Dir); {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case !info.IsDir():
		return fmt.Errorf("%s is not a directory", e.Dir)
	}
	if err := e.publish(ctx); err != nil {
		return err
	}
	answered, err := e.answer(ctx)
	if err != nil || !answered {
		return err
	}
	return e.publish(ctx)
}

// publish writes the state file if the state has changed.
func (e *Exchange) publish(ctx context.Context) error {
	var document Document
	err := e.Product.Hold(func() error {
		return e.Store.InTx(ctx, func(q store.Queries) (err error) {
			document, err = e.current(ctx, q)
			return err
		})
	})
	if err != nil {
		return err
	}
	data, err := document.Encode()
	if err != nil {
		return err
	}
	path := filepath.Join(e.Dir, StateFile)
	if present, err := os.ReadFile(path); err == nil && bytes.Equal(present, data) {
		return nil
	}
	return write(path, data)
}

// current returns the document of the state visible to q. If the content
// differs from the last document, it becomes the next one of the chain.
func (e *Exchange) current(ctx context.Context, q store.Queries) (Document, error) {
	now := e.Now()
	content, err := e.Product.Export(ctx, q, now)
	if err != nil {
		return Document{}, err
	}
	last, err := stored(ctx, q)
	if err != nil {
		return Document{}, err
	}
	if last.Checksum != "" {
		settled, err := e.Product.Settle(last.Content, now)
		if err != nil {
			return Document{}, err
		}
		if bytes.Equal(settled, content) {
			last.Version = e.Version
			return last, nil
		}
	}
	document := last.next(e.Name, e.Version, content)
	return document, keep(ctx, q, document)
}

func stored(ctx context.Context, q store.Queries) (Document, error) {
	text, err := q.GetMeta(ctx, metaState)
	if errors.Is(err, store.ErrNotFound) {
		return Document{}, nil
	}
	if err != nil {
		return Document{}, err
	}
	return Decode([]byte(text))
}

func keep(ctx context.Context, q store.Queries, document Document) error {
	data, err := document.Encode()
	if err != nil {
		return err
	}
	return q.SetMeta(ctx, metaState, string(data))
}

// answer handles a waiting request and reports whether there was one.
func (e *Exchange) answer(ctx context.Context) (bool, error) {
	path := filepath.Join(e.Dir, RequestFile)
	switch info, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	case !info.Mode().IsRegular():
		return false, fmt.Errorf("%s is not a regular file", path)
	}
	// The request wraps the document in little more than its own checksum.
	data, err := rootfile.ReadLimited(path, MaxBytes+1024)
	if err != nil {
		return false, err
	}
	var request Request
	err = decodeStrict(data, &request)
	result := Result{Checksum: request.State.Checksum}
	if err != nil {
		err = fmt.Errorf("%w: %w", ErrInvalid, err)
	} else {
		result.Adopted, err = e.adopt(ctx, request)
	}
	if ctx.Err() != nil {
		// The service stops: the request stays for the next start.
		return false, ctx.Err()
	}
	if err != nil {
		result.Error = err.Error()
		e.Logger.Error("adopting the state of the partner failed", "state", result.Checksum, "adopted", result.Adopted, "error", err)
	} else {
		e.Logger.Info("state of the partner adopted", "state", result.Checksum)
	}
	result.At = e.Now().UTC().Truncate(time.Second)
	answer, err := json.Marshal(result)
	if err != nil {
		return true, err
	}
	if err := write(filepath.Join(e.Dir, ResultFile), answer); err != nil {
		return true, err
	}
	return true, os.Remove(path)
}

func (e *Exchange) adopt(ctx context.Context, request Request) (bool, error) {
	state := request.State
	if err := state.check(); err != nil {
		return false, err
	}
	if state.Product != e.Name || state.Version != e.Version {
		return false, fmt.Errorf("the state is from %s %s, this node runs %s %s", state.Product, state.Version, e.Name, e.Version)
	}
	now := e.Now()
	done := false
	adopted, err := e.Product.Adopt(ctx, state.Content, now, func(q store.Queries) error {
		local, err := e.current(ctx, q)
		if err != nil {
			return err
		}
		if local.Checksum == state.Checksum {
			// Adopted before, but the service stopped before the answer.
			done = true
			return errDone
		}
		if local.Checksum != request.Replaces {
			return ErrLocalChanged
		}
		if err := keep(ctx, q, state); err != nil {
			return err
		}
		return q.AddAudit(ctx, store.AuditEntry{Time: now, Username: store.SystemUser, Action: ActionAdopt,
			Details: fmt.Sprintf("%s replaces %s", state.Checksum, local.Checksum)})
	})
	if done {
		return true, nil
	}
	return adopted, err
}

// errDone ends an adoption that has nothing to do.
var errDone = errors.New("state already adopted")

func write(path string, data []byte) error {
	return atomicfile.Write(path, data, 0o600)
}
