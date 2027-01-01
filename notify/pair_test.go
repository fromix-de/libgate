package notify

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fromix-de/libgate/alarm"
	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/pairstate"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
)

func TestWatch(t *testing.T) {
	now := time.Date(2026, 12, 8, 7, 0, 0, 0, berlin)
	service, mailer := newService(t, &now)
	values := service.Settings.Common()
	values.Notify.Events = append(values.Notify.Events, store.EventPair)
	status := &pairstate.Status{Partner: "gate2", Paired: true, Shared: []string{"198.51.100.1"}, Result: string(pairstate.Same)}
	service.Pair = func() *pairstate.Status { return status }
	service.Settings = selected{service.Settings, values}
	run := func(contact bool) error {
		t.Helper()
		now = now.Add(time.Minute)
		status.Updated = now
		if contact {
			status.Contact, status.Synced = now, now
		}
		return service.Watch(context.Background())
	}
	check := func(what string, sent int) {
		t.Helper()
		if len(mailer.sent) != sent {
			t.Fatalf("%s: %d e-mails, want %d: %+v", what, len(mailer.sent), sent, mailer.sent)
		}
	}
	if err := run(true); err != nil {
		t.Fatal(err)
	}
	check("first state", 0)

	now = now.Add(10 * time.Minute)
	if err := run(false); err != nil {
		t.Fatal(err)
	}
	check("one run is not enough", 0)
	mailer.err = errors.New("no server")
	if err := run(false); err == nil {
		t.Fatal("failed delivery not reported")
	}
	mailer.err = nil
	for range 3 {
		if err := run(false); err != nil {
			t.Fatal(err)
		}
	}
	check("problem, once and after the failed delivery", 1)
	if m := mailer.sent[0]; !strings.Contains(m.Body, "nicht erreichbar") || !strings.Contains(m.Subject, "proxy01") {
		t.Errorf("message = %+v", m)
	}

	status.Active = true
	if err := run(false); err != nil {
		t.Fatal(err)
	}
	check("takeover", 2)
	if !strings.Contains(mailer.sent[1].Body, "übernommen") {
		t.Errorf("takeover = %q", mailer.sent[1].Body)
	}
	if err := run(true); err != nil {
		t.Fatal(err)
	}
	check("not over yet", 2)
	for range 4 {
		if err := run(true); err != nil {
			t.Fatal(err)
		}
	}
	check("all-clear", 3)
	if m := mailer.sent[2]; !strings.Contains(m.Subject, "Entwarnung") || !strings.Contains(m.Body, "Behoben: Anderer Knoten") {
		t.Errorf("all-clear = %+v", m)
	}

	events, err := service.Store.Q().SystemEvents(context.Background(), now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var details []string
	for _, e := range events {
		details = append(details, e.Kind+":"+e.Detail)
	}
	if got := strings.Join(details, " "); got != "pair:missing pair:active" {
		t.Errorf("events = %s", got)
	}
}

// TestWatchAlarms follows alarms of the system and of the product: e-mails,
// their selection, the events of the daily summary and the overview.
func TestWatchAlarms(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 7, 0, 0, 0, berlin)
	service, mailer := newService(t, &now)
	values := service.Settings.Common()
	values.Notify.Events = []string{store.EventSystem, store.EventBackup}
	set := func() { service.Settings = selected{service.Settings, values} }
	set()
	text, _ := json.Marshal(gatectl.Textf("service %s is not running", "squid"))
	squid := alarm.Alarm{Event: store.EventSystem, Key: "service squid", Detail: string(text)}
	backup := alarm.Alarm{Event: store.EventBackup, Detail: "disk full"}
	loss := alarm.Alarm{Event: store.EventBackup, Key: "once", Detail: "lost", Once: true}
	var found []alarm.Alarm
	var broken error
	service.Alarms = []AlarmSource{func(context.Context) ([]alarm.Alarm, error) { return found, broken }}
	run := func(minutes int, list ...alarm.Alarm) {
		t.Helper()
		found = list
		for range minutes {
			now = now.Add(time.Minute)
			if err := service.Watch(ctx); !errors.Is(err, broken) {
				t.Fatal(err)
			}
		}
	}
	check := func(what string, sent int, parts ...string) {
		t.Helper()
		if len(mailer.sent) != sent {
			t.Fatalf("%s: %d e-mails, want %d: %+v", what, len(mailer.sent), sent, mailer.sent)
		}
		for _, part := range parts {
			if m := mailer.sent[sent-1]; !strings.Contains(m.Subject+m.Body, part) {
				t.Errorf("%s: no %q in %+v", what, part, m)
			}
		}
	}
	run(1, squid)
	check("a single sight", 0)
	run(3, squid, backup)
	check("two alarms, one after the other", 2)
	if !strings.Contains(mailer.sent[0].Body, "Dienst squid läuft nicht") || !strings.Contains(mailer.sent[0].Subject, "Störung") {
		t.Errorf("message = %+v", mailer.sent[0])
	}
	if list, err := service.SystemAlarms(ctx, service.Catalog.Translator("de")); err != nil || len(list) != 1 || list[0] != "Dienst squid läuft nicht" {
		t.Errorf("overview = %q, %v", list, err)
	}
	broken = errors.New("not readable")
	run(10)
	check("nothing ends while a source fails", 2)
	broken = nil
	run(1)
	check("one e-mail for both ends", 3, "Entwarnung", "Behoben: Dienst squid läuft nicht")

	values.Notify.Immediate = false
	set()
	run(2, squid)
	values.Notify.Immediate = true
	set()
	run(3, squid)
	run(10)
	check("an alarm from before the switch, and its end", 3)

	run(2, loss)
	check("an occurrence", 4)
	run(10)
	check("has no end", 4)

	run(2, squid)
	check("again", 5)
	run(361, squid)
	events, err := service.Store.Q().SystemEvents(ctx, now.Add(-24*time.Hour), now.Add(time.Hour))
	if err != nil || len(events) != 1 || events[0].Kind != store.EventSystem || events[0].Count != 4 {
		t.Errorf("events = %+v, %v", events, err)
	}
	if got := describe(service.Source, service.Catalog.Translator("de"), store.SystemEvent{Kind: store.EventLogHost, Detail: "192.0.2.9: closed"}, nil); got != "192.0.2.9: closed" {
		t.Errorf("event with free text = %q", got)
	}
}

// selected replaces the values of the settings.
type selected struct {
	settings.Store
	values settings.Values
}

func (s selected) Common() settings.Values { return s.values }
