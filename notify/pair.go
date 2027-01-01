package notify

import (
	"context"
	"slices"
	"time"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/pairstate"
	"github.com/fromix-de/libgate/store"
)

// Every change of a pair goes to the audit log and, as an event, into the
// daily summary. A takeover and severe problems are also alarms, see Watch.

const metaPairNoted = "notify.pair" // state in the audit log

// Roles of the node in the details of events.
const (
	pairActive  = "active"
	pairPassive = "passive"
)

// pairNote is what was reported about the pair.
type pairNote struct {
	Role     string   `json:"role,omitempty"`
	Problems []string `json:"problems,omitempty"`
	// Seen are the problems of the last run. A problem is reported when two
	// runs in a row find it: a transfer takes a moment.
	Seen []string `json:"seen,omitempty"`
}

// role returns the role of the node, "" without shared addresses.
func role(s *pairstate.Status) string {
	switch {
	case s == nil || !s.Paired || len(s.Shared) == 0:
		return ""
	case s.Active:
		return pairActive
	}
	return pairPassive
}

// next is the note for the state of the pair at now.
func (n pairNote) next(s *pairstate.Status, now time.Time) pairNote {
	var out pairNote
	if s == nil || !s.Paired {
		return out
	}
	out.Role = role(s)
	for _, p := range s.Problems(now) {
		out.Seen = append(out.Seen, p.Code)
		if slices.Contains(n.Seen, p.Code) || slices.Contains(n.Problems, p.Code) {
			out.Problems = append(out.Problems, p.Code)
		}
	}
	return out
}

// missing lists the codes of a that b does not have.
func missing(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(code string) bool { return slices.Contains(b, code) })
}

// PairText describes the detail of an event of the pair.
func PairText(t i18n.Translator, detail string) string { return t.T("notify.pair." + detail) }

func (s *Service) notePair(ctx context.Context, q store.Queries, status *pairstate.Status, now time.Time) error {
	var old pairNote
	err := readMeta(ctx, q, metaPairNoted, &old)
	if err != nil {
		return err
	}
	note := old.next(status, now)
	begun := missing(note.Problems, old.Problems)
	if note.Role != old.Role && note.Role != "" {
		s.audit(ctx, q, "pair.role", note.Role)
		// The first role is no change.
		if old.Role != "" {
			begun = append(begun, note.Role)
		}
	}
	for _, code := range begun {
		if code != note.Role {
			s.audit(ctx, q, "pair.problem", code)
		}
		if err = q.RecordSystemEvent(ctx, store.EventPair, code, now); err != nil {
			return err
		}
	}
	for _, code := range missing(old.Problems, note.Problems) {
		s.audit(ctx, q, "pair.solved", code)
	}
	return writeMeta(ctx, q, metaPairNoted, note)
}
