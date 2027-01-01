package webui

import (
	"testing"
	"time"

	"github.com/fromix-de/libgate/store"
)

func TestBuildDay(t *testing.T) {
	loc := time.FixedZone("test", 3600)
	now := time.Date(2026, 12, 22, 10, 30, 0, 0, loc)
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, loc) }
	today := []store.HourCount{
		{Hour: at(22, 9), Allowed: 100, Denied: 4},
		{Hour: at(22, 10), Allowed: 50, Denied: 0},
	}
	past := []store.HourCount{
		{Hour: at(20, 9), Allowed: 80, Denied: 0},
		{Hour: at(21, 9), Allowed: 120, Denied: 0},
		{Hour: at(21, 10), Allowed: 100, Denied: 0},
	}
	chart := buildDay(today, past, loc, now)
	if chart.Total != 154 || chart.Denied != 4 || len(chart.Hours) != 24 {
		t.Fatalf("totals %d/%d, %d hours", chart.Total, chart.Denied, len(chart.Hours))
	}
	nine := chart.Hours[9]
	if nine.AH != dayUp || nine.AY != 0 || nine.BH != dayDown {
		t.Fatalf("hour 9: %+v", nine)
	}
	if !chart.Hours[11].Later || chart.Hours[10].Later {
		t.Fatal("hours after the current one must be marked as later")
	}
	if chart.Hours[10].BH != 0 {
		t.Fatal("an hour without denied events has no such bar")
	}
	// Mean of two days: hour 9 = 100, hour 10 = 50; expected so far
	// 100 + 50 * 0.5 = 125, today 154.
	if !chart.HasCompare || chart.Compare < 23.1 || chart.Compare > 23.3 {
		t.Fatalf("compare %.2f", chart.Compare)
	}
	if chart.Trend != "above" {
		t.Fatalf("trend %q", chart.Trend)
	}
	if chart.NowX != 10.5*dayBarWidth || chart.Avg == "" {
		t.Fatalf("now %.1f, avg %q", chart.NowX, chart.Avg)
	}
	if empty := buildDay(today, nil, loc, now); empty.HasCompare || empty.Avg != "" {
		t.Fatal("without previous days there is no mean")
	}
}
