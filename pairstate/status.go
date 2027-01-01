package pairstate

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// StatusFile is written by gatectl every minute and after each change of the
// pair, readable by the service.
const StatusFile = "status.json"

// Late is how old a contact or a comparison may be before it is reported.
// The nodes compare every minute.
const Late = 5 * time.Minute

// Status describes the pair as one node sees it.
type Status struct {
	Node    string `json:"node"`
	Partner string `json:"partner"`
	// Management is the address of the partner for its administration.
	Management string `json:"management,omitempty"`
	// Paired is false while a code is open or the keys are exchanged only.
	Paired bool `json:"paired"`
	// Shared lists the addresses both nodes can serve.
	Shared []string  `json:"shared,omitempty"`
	Active bool      `json:"active"`         // this node serves them
	Since  time.Time `json:"since,omitzero"` // start of the present role
	// Preferred is the host name of the node that takes the addresses back
	// after its return; empty: none does. Stay: this is the preferred node,
	// but an administrator chose the other one until the next start.
	Preferred string `json:"preferred,omitempty"`
	Stay      bool   `json:"stay,omitempty"`

	Held    bool      `json:"held"`             // not compared since the start of the system
	Both    bool      `json:"both"`             // both nodes are active
	Stale   time.Time `json:"stale,omitzero"`   // took over with the state of this time
	Contact time.Time `json:"contact,omitzero"` // last contact in either direction
	Synced  time.Time `json:"synced,omitzero"`  // last time the product states were equal
	Result  string    `json:"result,omitempty"` // of the last comparison
	Error   string    `json:"error,omitempty"`

	// Groups of system settings: waiting for the transfer, different without
	// a transfer, and not readable on one of the nodes.
	Open       []string  `json:"open,omitempty"`
	Different  []string  `json:"different,omitempty"`
	Unreadable []string  `json:"unreadable,omitempty"`
	Updated    time.Time `json:"updated"`
}

// ResultVersion is the result for different products or versions, which are
// not compared.
const ResultVersion = "version"

// Codes of a problem, ordered by weight.
const (
	ProblemBoth       = "both"       // both nodes are active
	ProblemMissing    = "missing"    // no contact to the partner
	ProblemStale      = "stale"      // active with a state that may be outdated
	ProblemConflict   = "conflict"   // both nodes were changed
	ProblemBehind     = "behind"     // the states have been different for too long
	ProblemVersion    = "version"    // different versions, no comparison
	ProblemOpen       = "open"       // settings not transferred yet
	ProblemDifferent  = "different"  // settings differ
	ProblemUnreadable = "unreadable" // settings cannot be compared
	ProblemSilent     = "silent"     // gatectl no longer reports
)

// Problem is a state of the pair an administrator has to know.
type Problem struct {
	Code   string
	Severe bool      // protection or the takeover is in question
	At     time.Time // time the text names, such as the last contact
	Groups []string
	Detail string
}

// ReadOnly reports whether the shared configuration may only be changed on
// the partner.
func (s *Status) ReadOnly() bool {
	return s != nil && s.Paired && len(s.Shared) > 0 && !s.Active
}

// Problems lists what is wrong at now.
func (s *Status) Problems(now time.Time) []Problem {
	if s == nil || !s.Paired {
		return nil
	}
	if now.Sub(s.Updated) > Late {
		return []Problem{{Code: ProblemSilent, Severe: true, At: s.Updated}}
	}
	var out []Problem
	add := func(present bool, p Problem) {
		if present {
			out = append(out, p)
		}
	}
	missing := now.Sub(s.Contact) > Late
	add(s.Both, Problem{Code: ProblemBoth, Severe: true})
	add(missing, Problem{Code: ProblemMissing, Severe: true, At: s.Contact, Detail: s.Error})
	add(!s.Stale.IsZero(), Problem{Code: ProblemStale, Severe: true, At: s.Stale})
	switch {
	case s.Result == string(Conflict):
		add(true, Problem{Code: ProblemConflict, Severe: true, At: s.Synced})
	case missing:
	case s.Result == ResultVersion:
		add(true, Problem{Code: ProblemVersion})
	default:
		add(now.Sub(s.Synced) > Late, Problem{Code: ProblemBehind, Severe: true, At: s.Synced, Detail: s.Error})
	}
	add(len(s.Open) > 0, Problem{Code: ProblemOpen, Severe: true, Groups: s.Open})
	add(len(s.Different) > 0, Problem{Code: ProblemDifferent, Groups: s.Different})
	add(len(s.Unreadable) > 0, Problem{Code: ProblemUnreadable, Groups: s.Unreadable})
	return out
}

// ReadStatus reads the status in the exchange directory; nil without a pair.
func ReadStatus(dir string) (*Status, error) {
	data, err := os.ReadFile(filepath.Join(dir, StatusFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s := new(Status)
	if err = json.Unmarshal(data, s); err != nil {
		return nil, err
	}
	return s, nil
}
