package system

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fromix-de/libgate/alarm"
	"github.com/fromix-de/libgate/gatectl"
)

// logGate answers with one state of the log host.
type logGate struct {
	info  gatectl.SystemInfo
	calls int
}

func (g *logGate) Call(_ context.Context, r gatectl.Request) (gatectl.Response, error) {
	g.calls++
	info := g.info
	return gatectl.Response{System: &info}, nil
}

func TestLogTile(t *testing.T) {
	e := newUpdatesEnv(t)
	gate := &logGate{info: gatectl.SystemInfo{LogHost: "192.0.2.9", LogLink: &gatectl.LogLink{State: gatectl.LogFailed, Detail: gatectl.Plain("connection close")}}}
	e.p.client = &tracker{caller: gate}
	ctx := context.Background()
	if _, err := e.p.logInfo(ctx, "admin", 0); err != nil {
		t.Fatal(err)
	}
	// The overview reuses the last check until a setting changes.
	calls := gate.calls
	if tile := e.p.logTile(ctx, "admin"); tile == nil || tile.Status != "warn" || tile.StatusKey != "system.log_failed" || gate.calls != calls {
		t.Errorf("tile %+v, %d calls", tile, gate.calls-calls)
	}
	gate.info.LogLink = &gatectl.LogLink{State: gatectl.LogConnected}
	e.p.forgetLog()
	if tile := e.p.logTile(ctx, "admin"); tile == nil || tile.Status != "ok" {
		t.Errorf("tile %+v", tile)
	}
	gate.info = gatectl.SystemInfo{}
	e.p.forgetLog()
	if tile := e.p.logTile(ctx, "admin"); tile != nil {
		t.Errorf("tile without a log host: %+v", tile)
	}
}

// alarmGate answers with alarms or an error.
type alarmGate struct {
	alarms []alarm.Item
	err    error
}

func (g alarmGate) Call(context.Context, gatectl.Request) (gatectl.Response, error) {
	return gatectl.Response{Alarms: g.alarms}, g.err
}

func TestAlarms(t *testing.T) {
	e := newUpdatesEnv(t)
	found := alarm.Alarm{Event: "system", Key: "pf", Delay: time.Hour}
	e.p.client = &tracker{caller: alarmGate{alarms: []alarm.Item{{Alarm: found}}}}
	found.Delay = 0
	if list, err := e.p.Alarms(context.Background()); err != nil || len(list) != 1 || list[0] != found {
		t.Errorf("alarms = %+v, %v", list, err)
	}
	e.p.client = &tracker{caller: alarmGate{err: errors.New("timeout")}}
	if list, err := e.p.Alarms(context.Background()); err == nil || len(list) != 1 || list[0].Key != "gatectl" {
		t.Errorf("without an answer = %+v, %v", list, err)
	}
}
