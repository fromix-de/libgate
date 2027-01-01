package system

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/fromix-de/libgate/alarm"
	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/store"
)

const (
	// logAction is the form of the log host.
	logAction = "time/syslog"
	// logAge is how long the overview reuses the last check.
	logAge = time.Minute
)

// logWatch keeps the last check of the connection to the log host.
type logWatch struct {
	mu      sync.Mutex
	info    *gatectl.SystemInfo
	checked time.Time
}

// logInfo returns the settings with the state of the connection to the log
// host, not older than age.
func (p *page) logInfo(ctx context.Context, actor string, age time.Duration) (*gatectl.SystemInfo, error) {
	p.log.mu.Lock()
	defer p.log.mu.Unlock()
	if p.log.info != nil && time.Since(p.log.checked) < age {
		return p.log.info, nil
	}
	response, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpSystem, Actor: actor, Detail: gatectl.DetailLog})
	if err != nil || response.System == nil {
		p.log.info = nil
		return nil, err
	}
	p.log.info, p.log.checked = response.System, time.Now()
	return response.System, nil
}

// forwardRequests sets whether the request log of the product goes to the log
// host; without a log host it does not.
func (p *page) forwardRequests(r *http.Request) error {
	requests := p.env.RequestLog
	if requests == nil {
		return nil
	}
	on := r.PostFormValue("log_requests") == "1" && strings.TrimSpace(r.PostFormValue("log_host")) != ""
	if on == requests.Forwarded() {
		return nil
	}
	err := requests.SetForwarded(r.Context(), on)
	details := "syslog request log " + map[bool]string{true: "on", false: "off"}[on]
	if err != nil {
		details += module.AuditFailed + err.Error()
	}
	p.audit(r, "system.setting", details)
	return err
}

func (p *page) forgetLog() {
	p.log.mu.Lock()
	defer p.log.mu.Unlock()
	p.log.info = nil
}

// Alarms returns what gatectl found, the state of the log host included. When
// gatectl does not answer, that is an alarm itself.
func (p *page) Alarms(ctx context.Context) ([]alarm.Alarm, error) {
	response, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpAlarms, Actor: "system"})
	if err != nil {
		detail, _ := json.Marshal(gatectl.Textf("the system cannot be checked completely: %s", err))
		return []alarm.Alarm{{Event: store.EventSystem, Key: "gatectl", Detail: string(detail), Delay: 5 * time.Minute}}, err
	}
	var out []alarm.Alarm
	for _, a := range response.Alarms {
		// gatectl has waited already.
		a.Delay = 0
		out = append(out, a.Alarm)
	}
	return out, nil
}

// logState names the state of the connection for a badge.
func logState(s *gatectl.SystemInfo) (status, key string) {
	if s == nil || s.LogHost == "" {
		return "", ""
	}
	if s.LogLink == nil {
		return "warn", "system.unavailable_short"
	}
	switch s.LogLink.State {
	case gatectl.LogConnected:
		return "ok", "system.log_connected"
	case gatectl.LogWaiting:
		return "", "system.log_waiting"
	case gatectl.LogUnchecked:
		return "", "system.log_unchecked"
	}
	return "warn", "system.log_failed"
}

// logReasons explain what syslogd reports, by a part of its message.
var logReasons = []struct{ part, key string }{
	{"certificate verification failed", "system.log_reason_certificate"},
	{"connection close", "system.log_reason_closed"},
	{"refused", "system.log_reason_refused"},
	{"timed out", "system.log_reason_timeout"},
	{"No route to host", "system.log_reason_timeout"},
	{"Permission denied", "system.log_reason_filter"},
	{"hostname", "system.log_reason_name"},
	{"andshake", "system.log_reason_handshake"}, // of syslogd and of gatectl
}

// logReason returns the translation key of the cause of a failure.
func logReason(s *gatectl.SystemInfo) string {
	if s.LogLink == nil {
		return "system.unavailable"
	}
	for _, r := range logReasons {
		if strings.Contains(s.LogLink.Detail.String(), r.part) {
			return r.key
		}
	}
	return "system.log_reason_unknown"
}

// logTile shows the log host on the overview, nil without one.
func (p *page) logTile(ctx context.Context, actor string) *module.Tile {
	info, err := p.logInfo(ctx, actor, logAge)
	if err != nil || info == nil || info.LogHost == "" {
		return nil // the tile of the clock reports that gatectl does not answer
	}
	tile := &module.Tile{Path: base + logPage, TitleKey: "system.log_target", Lines: []string{info.LogHost}}
	tile.Status, tile.StatusKey = logState(info)
	return tile
}
