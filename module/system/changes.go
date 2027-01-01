package system

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/webui"
)

// tracker passes requests to gatectl and remembers the changes waiting for
// a confirmation, so that every page can point to them without asking
// gatectl again. What it remembers is a hint only: gatectl decides.
type tracker struct {
	caller
	mu          sync.Mutex
	net, source *gatectl.Pending
}

func (t *tracker) Call(ctx context.Context, r gatectl.Request) (gatectl.Response, error) {
	response, err := t.caller.Call(ctx, r)
	if err != nil {
		return response, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	switch r.Op {
	case gatectl.OpState:
		if s := response.State; s != nil {
			t.net, t.source = s.Pending, s.Access.Pending
		}
	case gatectl.OpNet, gatectl.OpRollback, gatectl.OpConfirm:
		t.net = response.Pending
	case gatectl.OpSource, gatectl.OpSourceConfirm:
		t.source = response.Pending
	}
	return response, nil
}

func (t *tracker) open() []*gatectl.Pending {
	t.mu.Lock()
	defer t.mu.Unlock()
	var open []*gatectl.Pending
	for _, p := range []*gatectl.Pending{t.net, t.source} {
		if p != nil && p.Deadline.After(time.Now()) {
			open = append(open, p)
		}
	}
	return open
}

// summary names the open change with the token, for the audit log.
func (t *tracker) summary(token string) string {
	for _, p := range t.open() {
		if p.Token == token {
			return p.Summary.String()
		}
	}
	return ""
}

// Waiting implements module.ChangeReporter.
func (p *page) Waiting() time.Time {
	var next time.Time
	for _, open := range p.client.open() {
		if next.IsZero() || open.Deadline.Before(next) {
			next = open.Deadline
		}
	}
	return next
}

// Changes implements module.ChangeReporter.
func (p *page) Changes(r *http.Request) (module.Changes, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var c module.Changes
	response, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpState, Actor: webui.CurrentUser(r).Username})
	if err != nil || response.State == nil {
		return c, err
	}
	s, language := response.State, p.env.Pages.Translator(r).Language
	if o := s.Pending; o != nil {
		c.Open = append(c.Open, module.OpenChange{TitleKey: "system.pending", HintKey: "system.pending_hint", Summary: o.Summary.In(language),
			Deadline: o.Deadline, Token: o.Token, Confirm: base + "confirm", TakeBack: base + "rollback"})
	}
	if o := s.Access.Pending; o != nil {
		c.Open = append(c.Open, module.OpenChange{TitleKey: "system.source_pending", HintKey: "system.access_pending", Summary: o.Summary.In(language),
			Deadline: o.Deadline, Token: o.Token, Confirm: base + "source-confirm"})
	}
	if !s.Previous.IsZero() {
		c.Last = &module.LastChange{Summary: s.Previous.In(language), Token: s.PreviousToken, TakeBack: base + "rollback"}
	}
	return c, nil
}
