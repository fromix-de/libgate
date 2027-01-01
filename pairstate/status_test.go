package pairstate

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestProblems(t *testing.T) {
	now := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	good := Status{Paired: true, Shared: []string{"192.0.2.1"}, Active: true, Contact: now, Synced: now, Result: string(Same), Updated: now}
	old := now.Add(-time.Hour)
	for name, test := range map[string]struct {
		change func(*Status)
		want   []string
	}{
		"good":       {func(*Status) {}, nil},
		"not paired": {func(s *Status) { s.Paired, s.Contact = false, old }, nil},
		"silent":     {func(s *Status) { s.Updated, s.Both = old, true }, []string{ProblemSilent}},
		"missing":    {func(s *Status) { s.Contact, s.Synced = old, old }, []string{ProblemMissing}},
		"takeover":   {func(s *Status) { s.Contact, s.Synced, s.Stale = old, old, old }, []string{ProblemMissing, ProblemStale}},
		"conflict":   {func(s *Status) { s.Result, s.Synced = string(Conflict), old }, []string{ProblemConflict}},
		"version":    {func(s *Status) { s.Result, s.Synced = ResultVersion, old }, []string{ProblemVersion}},
		"behind":     {func(s *Status) { s.Result, s.Synced = string(LocalNewer), old }, []string{ProblemBehind}},
		"just newer": {func(s *Status) { s.Result = string(LocalNewer) }, nil},
		"both":       {func(s *Status) { s.Both = true }, []string{ProblemBoth}},
		"settings": {func(s *Status) {
			s.Open, s.Different, s.Unreadable = []string{"dns"}, []string{"time"}, []string{"access"}
		},
			[]string{ProblemOpen, ProblemDifferent, ProblemUnreadable}},
	} {
		s := good
		test.change(&s)
		var got []string
		for _, p := range s.Problems(now) {
			got = append(got, p.Code)
		}
		if len(got) != len(test.want) {
			t.Errorf("%s: %v, want %v", name, got, test.want)
			continue
		}
		for i := range got {
			if got[i] != test.want[i] {
				t.Errorf("%s: %v, want %v", name, got, test.want)
			}
		}
	}
	if (*Status)(nil).Problems(now) != nil || (*Status)(nil).ReadOnly() || good.ReadOnly() {
		t.Error("no pair or an active node is read-only")
	}
	good.Active = false
	if !good.ReadOnly() {
		t.Error("the passive node is not read-only")
	}
}

func TestReadStatus(t *testing.T) {
	dir := t.TempDir()
	if s, err := ReadStatus(dir); s != nil || err != nil {
		t.Fatal(s, err)
	}
	path := filepath.Join(dir, StatusFile)
	if err := os.WriteFile(path, []byte(`{"node":"a","paired":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if s, err := ReadStatus(dir); err != nil || s.Node != "a" || !s.Paired {
		t.Fatal(s, err)
	}
	if err := os.WriteFile(path, []byte(`{`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadStatus(dir); err == nil {
		t.Error("damaged status accepted")
	}
}
