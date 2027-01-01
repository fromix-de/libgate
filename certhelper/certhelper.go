// Package certhelper connects the unprivileged service of a product with its
// certificate helper. The private keys of these certificates must never be
// readable by the web interface; everything that touches them runs in the
// helper: the same program, started by doas(1) as root with the arguments
// "-config <file> tls <action>". The helper reads its paths from the
// root-owned config.yaml, takes a request as JSON on stdin and answers with
// JSON that contains no key material.
package certhelper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fromix-de/libgate/cert"
	"github.com/fromix-de/libgate/doas"
	"github.com/fromix-de/libgate/rootfile"
)

const (
	// maxRequest limits a request: a PEM file and its encoding.
	maxRequest = 2*cert.MaxPEMBytes + 4096
	maxAnswer  = 1 << 20
)

// Runner executes the helper with arguments and stdin and returns stdout.
type Runner func(ctx context.Context, args []string, stdin []byte) ([]byte, error)

// Doas returns the Runner that starts helper as root. The helper can not be
// killed from here, so timeout must exceed its own limit: giving up earlier
// only loses its result.
func Doas(path, helper string, timeout time.Duration) Runner {
	return func(ctx context.Context, args []string, stdin []byte) ([]byte, error) {
		return doas.Run(ctx, doas.Command{Doas: path, Args: append([]string{"-n", helper}, args...), Stdin: stdin,
			Timeout: timeout, Label: "tls helper"})
	}
}

// answer is what the helper prints. S is the product's state of its
// certificates.
type answer[S any] struct {
	Status S      `json:"status"`
	Error  string `json:"error,omitempty"`
	// Reason is the text of the known error that Error is about.
	Reason string `json:"reason,omitempty"`
}

// Answer writes the answer of the helper: the state after an action and the
// error of the action. reasons are the errors the client recognises.
func Answer[S any](out io.Writer, status S, err error, reasons ...error) error {
	a := answer[S]{Status: status}
	if err != nil {
		a.Error = err.Error()
		if reason := match(reasons, func(known error) bool { return errors.Is(err, known) }); reason != nil {
			a.Reason = reason.Error()
		}
	}
	return json.NewEncoder(out).Encode(a)
}

// Decode reads the request of an action.
func Decode(in io.Reader, request any) error {
	decoder := json.NewDecoder(io.LimitReader(in, maxRequest))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(request); err != nil {
		return fmt.Errorf("read request: %w", err)
	}
	return nil
}

func match(reasons []error, is func(error) bool) error {
	for _, reason := range reasons {
		if is(reason) {
			return reason
		}
	}
	return nil
}

// Client calls the helper and keeps the state it reported last.
type Client[S any] struct {
	run        Runner
	configPath string
	reasons    []error

	mu     sync.Mutex
	last   S
	loaded bool
}

// NewClient returns a client for the helper with the configuration file at
// configPath. reasons are those of Answer.
func NewClient[S any](run Runner, configPath string, reasons ...error) *Client[S] {
	return &Client[S]{run: run, configPath: configPath, reasons: reasons}
}

// Call runs an action and returns the state after it. request is nil for an
// action without one.
func (c *Client[S]) Call(ctx context.Context, action string, request any) (S, error) {
	var none S
	var stdin []byte
	if request != nil {
		var err error
		if stdin, err = json.Marshal(request); err != nil {
			return none, err
		}
		if len(stdin) > maxRequest {
			return none, cert.ErrTooLarge
		}
	}
	output, err := c.run(ctx, []string{"-config", c.configPath, "tls", action}, stdin)
	if err != nil {
		return none, err
	}
	if len(output) > maxAnswer {
		return none, errors.New("the answer of the tls helper is too long")
	}
	var a answer[S]
	if err := json.Unmarshal(output, &a); err != nil {
		return none, fmt.Errorf("answer of the tls helper: %w", err)
	}
	c.mu.Lock()
	c.last, c.loaded = a.Status, true
	c.mu.Unlock()
	if a.Error == "" {
		return a.Status, nil
	}
	return a.Status, &actionError{text: a.Error, reason: match(c.reasons, func(known error) bool { return known.Error() == a.Reason })}
}

// Cached returns the state the helper reported last, without calling it.
func (c *Client[S]) Cached() (status S, loaded bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last, c.loaded
}

// actionError is the error of an action with its known reason, if any.
type actionError struct {
	text   string
	reason error
}

func (e *actionError) Error() string { return e.text }
func (e *actionError) Unwrap() error { return e.reason }

// Owner is the account that reads the installed files.
type Owner struct{ UID, GID int }

// LookupOwner returns the ids of an account and its primary group. It fails
// when the helper does not run as root.
func LookupOwner(account string) (Owner, error) {
	if !rootfile.RunningAsRoot() {
		return Owner{}, errors.New("the tls helper must run as root (through doas)")
	}
	uid, uidOK := rootfile.LookupUID(account)
	gid, gidOK := rootfile.LookupGID(account)
	if !uidOK || !gidOK {
		return Owner{}, fmt.Errorf("account %s not found", account)
	}
	return Owner{UID: uid, GID: gid}, nil
}

// MakeDirs creates missing directories, parents first, that belong to root
// and the group gid.
func MakeDirs(gid int, dirs ...string) error {
	for _, dir := range dirs {
		err := os.Mkdir(filepath.Clean(dir), 0o750)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err == nil {
			err = rootfile.Chown(dir, 0, gid)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
