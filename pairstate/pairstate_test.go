package pairstate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/store"
)

func document(t *testing.T, previous Document, content string) Document {
	t.Helper()
	return previous.next("test", "1", json.RawMessage(content))
}

func TestCompare(t *testing.T) {
	base := document(t, Document{}, `"base"`)
	one := document(t, base, `"one"`)
	two := document(t, one, `"two"`)
	other := document(t, base, `"other"`)
	again := document(t, other, `"two"`)
	for _, test := range []struct {
		name           string
		local, partner Document
		want           Relation
	}{
		{"same", one, one, Same},
		{"several changes on one side", base, two, PartnerNewer},
		{"the other way round", two, base, LocalNewer},
		{"changes on both sides", two, other, Conflict},
		{"no common state", one, document(t, Document{}, `"one more"`), Conflict},
	} {
		if got := Compare(test.local.Head(), test.partner.Head()); got != test.want {
			t.Errorf("%s: %s, want %s", test.name, got, test.want)
		}
	}
	// Equal content on different ways: both nodes choose the same chain.
	if a, b := Compare(two.Head(), again.Head()), Compare(again.Head(), two.Head()); a == b || a == Conflict || b == Conflict {
		t.Errorf("equal content: %s and %s", a, b)
	}
}

func TestChainIsLimited(t *testing.T) {
	d := document(t, Document{}, `0`)
	for range maxAncestors + 5 {
		d = document(t, d, `0`)
	}
	if len(d.Ancestors) != maxAncestors || d.check() != nil {
		t.Errorf("%d ancestors, %v", len(d.Ancestors), d.check())
	}
}

func TestDecodeRejectsDamage(t *testing.T) {
	data, err := document(t, document(t, Document{}, `1`), `{"a":"b"}`).Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(data); err != nil {
		t.Fatalf("valid document: %v", err)
	}
	text := string(data)
	for name, damaged := range map[string]string{
		"content":       strings.Replace(text, `"b"`, `"c"`, 1),
		"cut off":       text[:len(text)-5],
		"trailing data": text + "{}",
		"unknown field": strings.Replace(text, `{"schema"`, `{"extra":1,"schema"`, 1),
		"schema":        strings.Replace(text, `"schema":1`, `"schema":2`, 1),
		"empty":         "",
	} {
		if _, err := Decode([]byte(damaged)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// fakeProduct keeps its content in the meta table.
type fakeProduct struct {
	db   *store.Store
	fail error
}

const metaContent = "content"

func (p fakeProduct) Hold(fn func() error) error { return fn() }

func (p fakeProduct) Export(ctx context.Context, q store.Queries, _ time.Time) (json.RawMessage, error) {
	text, err := q.GetMeta(ctx, metaContent)
	return json.RawMessage(text), err
}

func (p fakeProduct) Settle(content json.RawMessage, _ time.Time) (json.RawMessage, error) {
	return content, nil
}

func (p fakeProduct) Adopt(ctx context.Context, content json.RawMessage, _ time.Time, within func(store.Queries) error) (bool, error) {
	err := p.db.InTx(ctx, func(q store.Queries) error {
		if err := within(q); err != nil {
			return err
		}
		if err := q.SetMeta(ctx, metaContent, string(content)); err != nil {
			return err
		}
		return p.fail
	})
	return err == nil, err
}

type node struct {
	*Exchange
	t *testing.T
}

func newNode(t *testing.T, content string) node {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"), time.Second, store.Schema{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	n := node{&Exchange{Dir: filepath.Join(t.TempDir(), "pair"), Name: "test", Version: "1", Store: db, Product: fakeProduct{db: db},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: time.Now}, t}
	n.set(content)
	return n
}

func (n node) set(content string) {
	n.t.Helper()
	if err := n.Store.Q().SetMeta(context.Background(), metaContent, content); err != nil {
		n.t.Fatal(err)
	}
}

func (n node) state() Document {
	n.t.Helper()
	if err := n.Run(context.Background()); err != nil {
		n.t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(n.Dir, StateFile))
	if err != nil {
		n.t.Fatal(err)
	}
	d, err := Decode(data)
	if err != nil {
		n.t.Fatal(err)
	}
	return d
}

func (n node) request(request Request) Result {
	n.t.Helper()
	data, err := json.Marshal(request)
	if err != nil {
		n.t.Fatal(err)
	}
	path := filepath.Join(n.Dir, RequestFile)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		n.t.Fatal(err)
	}
	n.state()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		n.t.Errorf("request not removed: %v", err)
	}
	var result Result
	if data, err = os.ReadFile(filepath.Join(n.Dir, ResultFile)); err != nil {
		n.t.Fatal(err)
	}
	if err := json.Unmarshal(data, &result); err != nil {
		n.t.Fatal(err)
	}
	return result
}

func TestExchangeIsOffWithoutDirectory(t *testing.T) {
	n := newNode(t, `1`)
	if err := n.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := n.Store.Q().GetMeta(context.Background(), metaState); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("state kept on a single node: %v", err)
	}
}

func TestExchange(t *testing.T) {
	a, b := newNode(t, `"a"`), newNode(t, `"b"`)
	for _, n := range []node{a, b} {
		if err := os.Mkdir(n.Dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	first, fresh := a.state(), b.state()
	if again := a.state(); again.Checksum != first.Checksum {
		t.Error("unchanged content became a new state")
	}
	if result := b.request(Request{Replaces: fresh.Checksum, State: first}); !result.Adopted || result.Error != "" {
		t.Fatalf("first adoption: %+v", result)
	}
	if got := b.state(); Compare(got.Head(), first.Head()) != Same {
		t.Errorf("state after the adoption: %+v", got)
	}
	entries, err := b.Store.Q().ListAudit(context.Background(), store.AuditFilter{Actions: []string{ActionAdopt}}, 0, 10)
	if err != nil || len(entries) != 1 {
		t.Errorf("audit: %v, %v", entries, err)
	}

	// The same request again, as after a stop before the answer.
	if result := b.request(Request{Replaces: fresh.Checksum, State: first}); !result.Adopted || result.Error != "" {
		t.Errorf("repeated adoption: %+v", result)
	}

	// Two changes in a row need only one adoption.
	a.set(`"a2"`)
	a.state()
	a.set(`"a3"`)
	third := a.state()
	if got := Compare(b.state().Head(), third.Head()); got != PartnerNewer {
		t.Fatalf("relation %s", got)
	}

	// A change after the comparison must not be lost.
	compared := b.state().Checksum
	b.set(`"b2"`)
	if result := b.request(Request{Replaces: compared, State: third}); result.Adopted || !strings.Contains(result.Error, ErrLocalChanged.Error()) {
		t.Errorf("changed state overwritten: %+v", result)
	}
	if got := b.state(); string(got.Content) != `"b2"` || Compare(got.Head(), third.Head()) != Conflict {
		t.Errorf("state after the refusal: %+v", got)
	}

	// A failure in the product keeps the state and the chain.
	before := b.state()
	b.Product = fakeProduct{db: b.Store, fail: errors.New("rejected")}
	if result := b.request(Request{Replaces: before.Checksum, State: third}); result.Adopted || result.Error != "rejected" {
		t.Errorf("rejected adoption: %+v", result)
	}
	if got := b.state(); got.Checksum != before.Checksum {
		t.Errorf("state after the failure: %+v", got)
	}

	b.Product = fakeProduct{db: b.Store}
	b.Version = "2"
	if got := b.state(); got.Checksum != before.Checksum || got.Version != "2" {
		t.Errorf("an update became a new state: %+v", got)
	}
	if result := b.request(Request{Replaces: before.Checksum, State: third}); result.Adopted || result.Error == "" {
		t.Errorf("state of another version adopted: %+v", result)
	}
}
