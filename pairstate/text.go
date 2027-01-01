package pairstate

import (
	"strings"
	"time"

	"github.com/fromix-de/libgate/i18n"
)

// Text describes the problem in the language of t.
func (p Problem) Text(t i18n.Translator, location *time.Location) string {
	key := "pair.problem." + p.Code
	switch p.Code {
	case ProblemMissing, ProblemStale, ProblemConflict, ProblemBehind, ProblemSilent:
		at := t.T("pair.never")
		if !p.At.IsZero() {
			at = p.At.In(location).Format("2006-01-02 15:04")
		}
		return t.T(key, at)
	case ProblemOpen, ProblemDifferent, ProblemUnreadable:
		return t.T(key, Groups(t, p.Groups))
	}
	return t.T(key)
}

// Groups names groups of system settings in the language of t.
func Groups(t i18n.Translator, groups []string) string {
	names := make([]string, len(groups))
	for i, g := range groups {
		names[i] = t.T("pair.group." + g)
	}
	return strings.Join(names, ", ")
}
