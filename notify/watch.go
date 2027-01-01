package notify

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/fromix-de/libgate/alarm"
	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/pairstate"
	"github.com/fromix-de/libgate/store"
)

// Alarms are states that are reported at once: with a line in the system log
// and, if switched on, with an e-mail when they begin and when they are over.
// The events of the daily summary stay as they are.

const metaAlarms = "notify.alarms"

// remindAfter is how often a lasting alarm of the system is recorded again,
// so that every daily summary names it. The other sources record their
// events themselves.
const remindAfter = 6 * time.Hour

// AlarmSource returns the present alarms of a part of the product. With an
// error the known alarms of the other parts are kept as well.
type AlarmSource func(ctx context.Context) ([]alarm.Alarm, error)

// watched is what was found and what was sent.
type watched struct {
	List alarm.List `json:"list,omitempty"`
	// Sent are the alarms in the e-mails so far, Muted those that began
	// while the e-mail was off. Ended waits for the all-clear.
	Sent  []alarm.Item `json:"sent,omitempty"`
	Muted []alarm.Item `json:"muted,omitempty"`
	Ended []alarm.Item `json:"ended,omitempty"`
	// Recorded is the last system event of an alarm of the system.
	Recorded map[string]time.Time `json:"recorded,omitempty"`
	Role     string               `json:"role,omitempty"`
	Takeover bool                 `json:"takeover,omitempty"` // to be sent
}

func same(a alarm.Item) func(alarm.Item) bool {
	return func(b alarm.Item) bool { return a.Event == b.Event && a.Key == b.Key }
}

// ofSystem reports whether gatectl found the alarm. It writes the lines in
// the system log itself.
func ofSystem(event string) bool { return event == store.EventSystem || event == store.EventLogHost }

// Watch reports the changes of the pair and of the alarms.
func (s *Service) Watch(ctx context.Context) error {
	now, q := s.Now(), s.Store.Q()
	var status *pairstate.Status
	var errs []error
	if s.Pair != nil {
		status = s.Pair()
		errs = append(errs, s.notePair(ctx, q, status, now))
	}
	return errors.Join(append(errs, s.watchAlarms(ctx, q, status, now))...)
}

func (s *Service) watchAlarms(ctx context.Context, q store.Queries, status *pairstate.Status, now time.Time) error {
	var w watched
	if err := readMeta(ctx, q, metaAlarms, &w); err != nil {
		return err
	}
	var found []alarm.Alarm
	for _, p := range status.Problems(now) {
		if p.Severe {
			found = append(found, alarm.Alarm{Event: store.EventPair, Key: p.Code, Detail: p.Code})
		}
	}
	var errs []error
	for _, source := range s.Alarms {
		list, err := source(ctx)
		found = append(found, list...)
		if err != nil {
			errs = append(errs, err)
		}
	}
	begun, ended := w.List.Update(found, len(errs) == 0, now)
	english := s.Catalog.Translator("en")
	for _, a := range begun {
		if !ofSystem(a.Event) {
			s.Logger.Warn("alarm", "event", a.Event, "text", s.alarmText(english, a, nil, now))
		}
	}
	for _, a := range ended {
		if !ofSystem(a.Event) {
			s.Logger.Info("alarm ended", "event", a.Event, "text", s.alarmText(english, a, nil, now))
		}
	}
	errs = append(errs, w.record(ctx, q, now))
	next := role(status)
	if w.Role == pairPassive && next == pairActive {
		w.Takeover = true
	}
	w.Role = next
	errs = append(errs, s.mailAlarms(ctx, q, &w, ended, status, now), writeMeta(ctx, q, metaAlarms, w))
	return errors.Join(errs...)
}

// record stores the alarms of the system as events of the daily summary.
func (w *watched) record(ctx context.Context, q store.Queries, now time.Time) error {
	recorded := map[string]time.Time{}
	for _, a := range w.List.Raised() {
		if !ofSystem(a.Event) {
			continue
		}
		key := a.Event + " " + a.Key
		at, known := w.Recorded[key]
		if !known || now.Sub(at) >= remindAfter {
			if err := q.RecordSystemEvent(ctx, a.Event, a.Detail, now); err != nil {
				return err
			}
			at = now
		}
		recorded[key] = at
	}
	w.Recorded = recorded
	return nil
}

// mailAlarms sends what changed since the last e-mail. After a failed
// delivery the next run tries again.
func (s *Service) mailAlarms(ctx context.Context, q store.Queries, w *watched, ended []alarm.Item, status *pairstate.Status, now time.Time) error {
	for _, a := range ended {
		if slices.ContainsFunc(w.Sent, same(a)) {
			w.Ended = append(w.Ended, a)
		}
	}
	values := s.Settings.Common()
	selected := func(event string) bool {
		return values.Notify.Enabled && values.Notify.Immediate && values.Notify.Selected(event)
	}
	raised := w.List.Raised()
	gone := func(a alarm.Item) bool { return !slices.ContainsFunc(raised, same(a)) }
	w.Sent, w.Muted = slices.DeleteFunc(w.Sent, gone), slices.DeleteFunc(w.Muted, gone)
	var begun []alarm.Item
	for _, a := range raised {
		switch {
		case slices.ContainsFunc(w.Sent, same(a)) || slices.ContainsFunc(w.Muted, same(a)):
		case selected(a.Event):
			begun = append(begun, a)
		default:
			// Switched on later, only new alarms are sent.
			w.Muted = append(w.Muted, a)
		}
	}
	w.Ended = slices.DeleteFunc(w.Ended, func(a alarm.Item) bool { return !selected(a.Event) })
	w.Takeover = w.Takeover && selected(store.EventPair)
	if len(begun)+len(w.Ended) == 0 && !w.Takeover {
		return nil
	}
	message := s.alarmMessage(s.Catalog.Translator(values.UI.DefaultLanguage), begun, w.Ended, w.Takeover, status, now)
	if err := s.send(ctx, q, values.Notify, message, "alarm"); err != nil {
		return err
	}
	w.Sent = append(w.Sent, begun...)
	w.Ended, w.Takeover = nil, false
	return nil
}

func (s *Service) alarmMessage(t i18n.Translator, begun, ended []alarm.Item, takeover bool, status *pairstate.Status, now time.Time) Message {
	sender := s.sender(s.Settings.Common())
	subject := "notify.alarm_subject_solved"
	var lines []string
	if takeover {
		subject = "notify.alarm_subject_takeover"
		lines = append(lines, "- "+PairText(t, pairActive))
	}
	for _, a := range begun {
		subject = "notify.alarm_subject"
		lines = append(lines, "- "+s.alarmText(t, a, status, now))
	}
	for _, a := range ended {
		lines = append(lines, "- "+t.T("notify.alarm_solved", s.alarmText(t, a, nil, now)))
	}
	at := now.In(s.Settings.Location()).Format(timeLayout)
	if status != nil && status.Paired {
		at += "\n" + t.T("notify.alarm_partner", status.Partner)
	}
	return Message{Subject: t.T(subject, sender.Product, sender.Hostname),
		Body: t.T("notify.alarm_body", sender.Product, sender.Hostname, at, strings.Join(lines, "\n"))}
}

// alarmText describes an alarm; with status, a problem of the pair in detail.
func (s *Service) alarmText(t i18n.Translator, a alarm.Item, status *pairstate.Status, now time.Time) string {
	if a.Event == store.EventPair {
		for _, p := range status.Problems(now) {
			if p.Code == a.Key {
				return p.Text(t, s.Settings.Location())
			}
		}
	}
	return describe(s.Source, t, store.SystemEvent{Kind: a.Event, Detail: a.Detail, FirstAt: a.Since, LastAt: a.Last, Count: 1},
		func(at time.Time) string { return at.In(s.Settings.Location()).Format(timeLayout) })
}

// SystemAlarms returns the present alarms of the system for the overview.
func (s *Service) SystemAlarms(ctx context.Context, t i18n.Translator) ([]string, error) {
	var w watched
	if err := readMeta(ctx, s.Store.Q(), metaAlarms, &w); err != nil {
		return nil, err
	}
	var out []string
	for _, a := range w.List.Raised() {
		if a.Event == store.EventSystem {
			out = append(out, systemText(t, a.Detail))
		}
	}
	return out, nil
}

// describe returns the text of a system event. The kinds of the core are the
// same for every product.
func describe(source Source, t i18n.Translator, event store.SystemEvent, formatTime func(time.Time) string) string {
	switch event.Kind {
	case store.EventPair:
		return PairText(t, event.Detail)
	case store.EventSystem, store.EventLogHost:
		return systemText(t, event.Detail)
	}
	return source.DescribeEvent(t, event, formatTime)
}

// systemText translates a text of gatectl, stored as JSON. Events of earlier
// versions are plain text.
func systemText(t i18n.Translator, detail string) string {
	var text gatectl.Text
	if json.Unmarshal([]byte(detail), &text) != nil {
		return detail
	}
	return text.In(t.Language)
}

// readMeta reads a value stored as JSON; without one, target stays as it is.
func readMeta(ctx context.Context, q store.Queries, key string, target any) error {
	text, err := metaOrEmpty(ctx, q, key)
	if err != nil || text == "" {
		return err
	}
	return json.Unmarshal([]byte(text), target)
}

func writeMeta(ctx context.Context, q store.Queries, key string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return q.SetMeta(ctx, key, string(data))
}
