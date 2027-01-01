package webui

import (
	"net/http"
	"strings"

	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/store"
)

// The page of the changes shows what happens to a change of the settings
// after it was saved: open changes of the system waiting for a confirmation,
// the draft and the last activations from the audit log.

const (
	changesPath  = "/settings/review"
	changesTitle = "settings.changes"
	// historyShown is the number of entries; the audit log has all of them.
	historyShown = 10
)

// Audit actions of the history.
const (
	actionActivate = "settings.activate"
	actionDiscard  = "settings.discard"
)

// historyActions are the audit actions the history shows with their
// headings. The system module writes the entries of system.
var historyActions = map[string]string{
	actionActivate:          "changes.activated",
	actionDiscard:           "changes.discarded",
	"system.confirm":        "changes.confirmed",
	"system.source_confirm": "changes.confirmed",
	"system.rollback":       "changes.taken_back",
}

// changesPage is the data of the page.
type changesPage struct {
	module.Changes
	module.Outcome
	Result  *activationResult // of the activation just made
	History []historyEntry
}

// historyEntry is an audit entry prepared for the history.
type historyEntry struct {
	store.AuditEntry
	LabelKey string
	Items    []string
	Failed   string
}

func (s *Server) handleReview(w http.ResponseWriter, r *http.Request) {
	s.showChanges(w, r, http.StatusOK, changesPage{})
}

func (s *Server) showChanges(w http.ResponseWriter, r *http.Request, status int, page changesPage) {
	var err error
	if page.Changes, err = s.Modules.Changes(r); err != nil {
		s.Logger.Error("reading the open changes failed", "error", err)
		if page.Error == "" && page.ErrorKey == "" {
			page.ErrorKey = "changes.unreadable"
		}
	}
	if page.History, err = s.history(r); err != nil {
		s.ServerError(w, r, err)
		return
	}
	s.Renderer.Render(w, r, status, "changes", changesTitle, page)
}

// RenderChanges implements module.PageRenderer.
func (r *Renderer) RenderChanges(w http.ResponseWriter, req *http.Request, outcome module.Outcome) {
	r.changes(w, req, outcome)
}

func (s *Server) history(r *http.Request) ([]historyEntry, error) {
	filter := store.AuditFilter{}
	for action := range historyActions {
		filter.Actions = append(filter.Actions, action)
	}
	// Refused passwords are in the audit log only.
	entries, err := s.Store.Q().ListAudit(r.Context(), filter, 0, 3*historyShown)
	if err != nil {
		return nil, err
	}
	var shown []historyEntry
	for _, e := range entries {
		if e.Details == auditBadPassword || len(shown) == historyShown {
			continue
		}
		h := historyEntry{AuditEntry: e, LabelKey: historyActions[e.Action]}
		if e.Action == actionActivate {
			h.Items, h.Failed = parseActivation(e.Details)
		} else {
			var text string
			if text, h.Failed, _ = strings.Cut(e.Details, module.AuditFailed); text != "" {
				h.Items = []string{text}
			}
		}
		shown = append(shown, h)
	}
	return shown, nil
}

// Audit details of an activation; the history reads them again.
const (
	auditBadPassword = "password check failed"
	auditApplied     = "applied="
	auditFailed      = " · failed="
	auditSeparator   = "; "
)

func activationDetails(result activationResult) string {
	details := auditApplied + strings.Join(result.Applied, auditSeparator)
	if result.Failed != "" {
		details += auditFailed + result.Failed + ": " + result.Error
	}
	return details
}

func parseActivation(details string) (applied []string, failed string) {
	text, ok := strings.CutPrefix(details, auditApplied)
	if !ok {
		return nil, details // refused as a whole
	}
	text, failed, _ = strings.Cut(text, auditFailed)
	if text != "" {
		applied = strings.Split(text, auditSeparator)
	}
	return applied, failed
}
