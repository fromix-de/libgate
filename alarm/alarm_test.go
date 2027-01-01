package alarm

import (
	"testing"
	"time"
)

func TestUpdate(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	var l List
	step := func(what string, after time.Duration, complete bool, begun, ended int, found ...Alarm) {
		t.Helper()
		now = now.Add(after)
		b, e := l.Update(found, complete, now)
		if len(b) != begun || len(e) != ended {
			t.Fatalf("%s: %d begun, %d ended, want %d and %d", what, len(b), len(e), begun, ended)
		}
	}
	disk, link := Alarm{Event: "system", Key: "disk"}, Alarm{Event: "system", Key: "link"}
	clock := Alarm{Event: "system", Key: "clock", Delay: 30 * time.Minute}

	step("first sight", 0, true, 0, 0, disk)
	step("gone again", time.Minute, true, 0, 0)
	step("first sight", time.Minute, true, 0, 0, disk)
	disk.Detail = "93%"
	step("lasts", time.Minute, true, 1, 0, disk, link)
	step("once only", time.Minute, true, 1, 0, disk, link)
	if raised := l.Raised(); len(raised) != 2 || raised[0].Detail != "93%" {
		t.Errorf("raised %+v", raised)
	}
	step("not read", 10*time.Minute, false, 0, 0)
	step("found again", time.Minute, true, 0, 0, disk, link)
	step("flap", 2*time.Minute, true, 0, 0, disk)
	step("flap", 2*time.Minute, true, 0, 0, disk, link)
	step("short", 4*time.Minute, true, 0, 0, disk)
	step("end", time.Minute, true, 0, 1, disk)

	step("delay", time.Minute, true, 0, 0, disk, clock)
	for range 7 {
		step("delay", 4*time.Minute, true, 0, 0, disk, clock)
	}
	step("delay over", 2*time.Minute, true, 1, 0, disk, clock)

	step("before a break", time.Minute, true, 0, 0, disk, clock, link)
	step("after a break the wait begins again", time.Hour, true, 0, 0, disk, clock, link)
	step("lasts", time.Minute, true, 1, 0, disk, clock, link)
	step("the same state twice", time.Minute, true, 0, 0, disk, clock, link, link)
}
