package store

import (
	"context"
	"time"
)

// DraftEntry is one saved form of the settings draft.
type DraftEntry struct {
	ID        int64
	Path      string // POST path the form is replayed to on activation
	Key       string // distinguishes several forms posted to one path
	Page      string // page the entry was saved on
	Title     string
	Form      string // URL-encoded form values
	Summary   string // JSON list of changed fields for display
	Reauth    bool   // activation asks for the password
	Base      string // state the entry was made from; activation refuses a changed state
	Author    string
	CreatedAt time.Time
}

// Draft lists the entries in the order they were first saved.
func (q Queries) Draft(ctx context.Context) ([]DraftEntry, error) {
	rows, err := q.q.QueryContext(ctx, "SELECT id, path, key, page, title, form, summary, reauth, base, author, created_at FROM draft ORDER BY id")
	return List("draft", func(r Row) (DraftEntry, error) {
		var e DraftEntry
		var created int64
		err := r.Scan(&e.ID, &e.Path, &e.Key, &e.Page, &e.Title, &e.Form, &e.Summary, &e.Reauth, &e.Base, &e.Author, &created)
		e.CreatedAt = FromUnix(created)
		return e, err
	}, rows, err)
}

// PutDraft stores an entry; it replaces the entry of the same path and key
// and keeps its position.
func (q Queries) PutDraft(ctx context.Context, e DraftEntry) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO draft (path, key, page, title, form, summary, reauth, base, author, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (path, key) DO UPDATE SET page = excluded.page, title = excluded.title, form = excluded.form, summary = excluded.summary,
			reauth = excluded.reauth, base = excluded.base, author = excluded.author, created_at = excluded.created_at`,
		e.Path, e.Key, e.Page, e.Title, e.Form, e.Summary, e.Reauth, e.Base, e.Author, UnixTime(e.CreatedAt))
	return Wrap("save draft", err)
}

// RebaseDraft moves the entries made from one state to another: the changes
// between them come from the activation of the same draft.
func (q Queries) RebaseDraft(ctx context.Context, from, to string) error {
	_, err := q.q.ExecContext(ctx, "UPDATE draft SET base = ? WHERE base = ? AND base <> ''", to, from)
	return Wrap("rebase draft", err)
}

// DeleteDraftKey removes the entry of path and key, if there is one.
func (q Queries) DeleteDraftKey(ctx context.Context, path, key string) error {
	_, err := q.q.ExecContext(ctx, "DELETE FROM draft WHERE path = ? AND key = ?", path, key)
	return Wrap("delete draft", err)
}

// DeleteDraft removes one entry.
func (q Queries) DeleteDraft(ctx context.Context, id int64) error {
	return Wrap("delete draft", AffectedOne(q.q.ExecContext(ctx, "DELETE FROM draft WHERE id = ?", id)))
}
