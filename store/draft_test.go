package store

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"
)

func TestDraftReplacesEntryOfSameForm(t *testing.T) {
	ctx := context.Background()
	var none fs.FS = fstest.MapFS{}
	db := open(t, filepath.Join(t.TempDir(), "test.db"), Schema{Migrations: none})
	q := db.Q()
	now := time.Unix(1700000000, 0)
	first := DraftEntry{Path: "/settings/display", Page: "/settings", Title: "Darstellung", Form: "a=1", Summary: "null", Author: "admin", CreatedAt: now}
	second := DraftEntry{Path: "/modules/system/net", Key: "vio0", Page: "/modules/system/", Title: "Adresse vio0", Form: "address=10.0.0.1%2F24", Summary: "[]", Reauth: true, Author: "admin", CreatedAt: now}
	for _, e := range []DraftEntry{first, second} {
		if err := q.PutDraft(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	first.Form, first.Author, first.Base = "a=2", "other", "abc"
	if err := q.PutDraft(ctx, first); err != nil {
		t.Fatal(err)
	}
	entries, err := q.Draft(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Form != "a=2" || entries[0].Author != "other" || entries[0].Base != "abc" || !entries[1].Reauth || entries[1].Key != "vio0" {
		t.Fatalf("entries = %+v", entries)
	}
	if err := q.DeleteDraftKey(ctx, "/modules/system/net", "vio0"); err != nil {
		t.Fatal(err)
	}
	if err := q.DeleteDraft(ctx, entries[1].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting a removed entry: %v", err)
	}
}
