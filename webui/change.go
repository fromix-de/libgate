package webui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/fromix-de/libgate/dnsptr"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/validate"
)

// What the handlers of the common pages and those of the products share.

const (
	maxDescriptionLength = 500
	maxSearchLength      = 200
)

// ValueContext passes a value with the page to a shared template; the template
// function valuectx returns it.
type ValueContext struct {
	Page  Page
	Value any
}

var errPTRLookup = errors.New("reverse lookup failed")

// WithID passes the number of the path to a handler. A path without one does
// not exist.
func WithID(handle func(w http.ResponseWriter, r *http.Request, id int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := PathID(r, "id")
		if !ok {
			http.NotFound(w, r)
			return
		}
		handle(w, r, id)
	}
}

// Change carries out a change together with its audit entry, whose details
// mutate returns. run is the transaction: that of a database or that of an
// applier, which also activates the change.
func Change[Q AuditWriter](s *Server, r *http.Request, run func(context.Context, func(Q) error) error, action string,
	mutate func(ctx context.Context, q Q) (details string, err error)) error {
	ctx := r.Context()
	return run(ctx, func(q Q) error {
		details, err := mutate(ctx, q)
		if err != nil {
			return err
		}
		return s.Audit(ctx, q, r, action, details)
	})
}

// CoreChange passes changes of common data to the applier of a product, whose
// queries contain the common ones.
func CoreChange[Q interface{ Core() store.Queries }](run func(context.Context, func(Q) error) error) func(context.Context, func(store.Queries) error) error {
	return func(ctx context.Context, change func(store.Queries) error) error {
		return run(ctx, func(q Q) error { return change(q.Core()) })
	}
}

// Answer returns to the page back with the outcome of a change: the error or
// the message done.
func (s *Server) Answer(w http.ResponseWriter, r *http.Request, back string, err error, done string) {
	if err != nil {
		s.Fail(w, r, back, err)
		return
	}
	Redirect(w, r, back, done)
}

// ClientPath is the page of a host.
func ClientPath(id int64) string { return fmt.Sprintf("/clients/%d", id) }

// GroupPath is the page of a group.
func GroupPath(id int64) string { return fmt.Sprintf("/groups/%d", id) }

// NameForm reads the name and the description of a form.
func NameForm(r *http.Request) (name, description string, err error) {
	if name, err = validate.Name(r.PostFormValue("name")); err != nil {
		return "", "", err
	}
	description, err = validate.Text(r.PostFormValue("description"), maxDescriptionLength)
	return name, description, err
}

// SearchText returns the search term of a list, empty for an invalid one.
func SearchText(query url.Values) string {
	search, err := validate.Text(query.Get("q"), maxSearchLength)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(search)
}

// QueryAddress returns the address a list is limited to, empty for none or an
// invalid one.
func QueryAddress(query url.Values) string {
	address, err := validate.IPAddress(query.Get("client"))
	if err != nil {
		return ""
	}
	return address.String()
}

// DescribeExpiry writes the end of an approval for the audit log.
func DescribeExpiry(expires time.Time) string {
	if expires.IsZero() {
		return "permanent"
	}
	return "until=" + expires.UTC().Format(time.RFC3339)
}

// RenameClient changes the alias of a host and returns to back.
func (s *Server) RenameClient(w http.ResponseWriter, r *http.Request, back string, id int64) {
	alias, err := validate.OptionalName(r.PostFormValue("alias"))
	if err == nil {
		err = Change(s, r, s.Store.InTx, "client.alias", func(ctx context.Context, q store.Queries) (string, error) {
			client, err := q.ClientByID(ctx, id)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%s alias=%q", client.Address, alias), q.SetClientAlias(ctx, id, alias)
		})
	}
	s.Answer(w, r, back, err, "saved")
}

// RenameGroup changes the name and the description of a group and returns to
// back.
func (s *Server) RenameGroup(w http.ResponseWriter, r *http.Request, back string, id int64) {
	name, description, err := NameForm(r)
	if err == nil {
		err = Change(s, r, s.Store.InTx, "group.update", func(ctx context.Context, q store.Queries) (string, error) {
			group, err := q.GroupByID(ctx, id)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("group=%q name=%q", group.Name, name), q.UpdateGroup(ctx, id, name, description)
		})
	}
	s.Answer(w, r, back, err, "saved")
}

// ResolveClient repeats the reverse lookup of a host at once and returns to
// back.
func (s *Server) ResolveClient(w http.ResponseWriter, r *http.Request, back string, worker *dnsptr.Worker, id int64) {
	ctx := r.Context()
	client, err := s.Store.Q().ClientByID(ctx, id)
	if err != nil {
		s.Fail(w, r, back, err)
		return
	}
	_, err = worker.ResolveNow(ctx, id, client.Address)
	done := "ptr_resolved"
	switch {
	case errors.Is(err, dnsptr.ErrNotFound):
		err, done = nil, "ptr_none"
	case err != nil:
		s.Logger.Warn("reverse lookup failed", "address", client.Address, "error", err)
		err = errPTRLookup
	}
	s.Answer(w, r, back, err, done)
}
