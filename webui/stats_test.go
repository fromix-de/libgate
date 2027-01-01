package webui

import (
	"net/url"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/store"
)

func TestStatsRanges(t *testing.T) {
	server := newTestEnv(t).server
	now := time.Date(2026, 12, 5, 14, 37, 0, 0, time.UTC)

	period, ok := server.parseStatsRange(url.Values{}, now)
	if !ok || period.Hours != 24 || period.Daily ||
		!period.To.Equal(time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)) || period.To.Sub(period.From) != 24*time.Hour {
		t.Fatalf("default range = %+v", period)
	}
	period, ok = server.parseStatsRange(url.Values{"from": {"2026-11-01"}, "to": {"2026-11-30"}}, now)
	if !ok || !period.Daily || !period.From.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) ||
		!period.To.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("custom range = %+v", period)
	}
	if _, ok := server.parseStatsRange(url.Values{"from": {"2026-12-01"}}, now); ok {
		t.Fatal("range without end accepted")
	}
	hourly, ok := server.parseStatsRange(url.Values{"from": {"2026-12-03T08:00"}, "to": {"2026-12-04T20:00"}}, now)
	if !ok || hourly.Daily || hourly.To.Sub(hourly.From) != 36*time.Hour ||
		!hourly.From.Equal(time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)) || hourly.FromDate != "2026-12-03" || hourly.ToDate != "2026-12-04" {
		t.Fatalf("hourly range = %+v", hourly)
	}
	for _, bounds := range [][2]string{{"2026-12-03T08:00", "2026-12-03T08:00"}, {"2026-12-03T08:00", "2026-12-03T07:00"}, {"2026-12-03T8", "2026-12-04"}} {
		if _, ok := server.parseStatsRange(url.Values{"from": {bounds[0]}, "to": {bounds[1]}}, now); ok {
			t.Errorf("range %v accepted", bounds)
		}
	}

	allowed, denied := server.buildCharts(period, []store.HourCount{
		{Hour: time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC), Allowed: 4, Denied: 1},
		{Hour: time.Date(2026, 11, 3, 11, 0, 0, 0, time.UTC), Allowed: 2, Denied: 3},
	})
	if len(allowed.Bars) != 30 || len(denied.Bars) != 30 || allowed.Max != 6 || denied.Max != 4 ||
		allowed.Bars[2].Value != 6 || denied.Bars[2].Value != 4 || allowed.Bars[0].Height != 0 {
		t.Fatalf("charts = %+v / %+v", allowed.Bars[:3], denied.Bars[:3])
	}
	if !slices.Equal(allowed.Ticks, []int64{6, 4, 2, 0}) || allowed.Bars[2].Height != 100 || allowed.Bars[2].Y != 0 {
		t.Fatalf("allowed scale = %v, bar %+v", allowed.Ticks, allowed.Bars[2])
	}
	if got := denied.Bars[2].Height; got < 66.6 || got > 66.7 {
		t.Fatalf("denied bar height = %v, want 2/3 of the chart", got)
	}
	if len(allowed.XLabels) != 5 || allowed.XLabels[0] != "01.11." || allowed.XLabels[4] != "30.11." {
		t.Fatalf("axis labels = %v", allowed.XLabels)
	}
}

func TestChartHelpers(t *testing.T) {
	for largest, want := range map[int64]int64{0: 1, 1: 1, 3: 1, 4: 2, 7: 5, 30: 10, 31: 20, 1420: 500, 12000: 5000} {
		if got := niceStep(largest); got != want {
			t.Errorf("niceStep(%d) = %d, want %d", largest, got, want)
		}
	}
	parts := TopParts([]store.StatsCount{
		{Key: "CONNECT", Requests: 50}, {Key: "GET", Requests: 30}, {Key: "POST", Requests: 10},
		{Key: "HEAD", Requests: 5}, {Key: "PUT", Requests: 3},
	}, 100)
	if len(parts) != 5 || parts[4].Label != "dashboard.other" || parts[4].Value != 5 || parts[0].Class != "c1" || !parts[0].Mono {
		t.Fatalf("top parts = %+v", parts)
	}
	share := MakeShare("t", "s", parts)
	if share.Total != 100 || share.Parts[1].X != 50 || share.Parts[1].Width != 30 || share.Parts[4].Percent != 5 {
		t.Fatalf("share = %+v", share)
	}
	if empty := MakeShare("t", "s", []SharePart{{Value: 0}, {Value: 0}}); len(empty.Parts) != 0 {
		t.Fatalf("empty share has parts: %+v", empty.Parts)
	}
}

func TestNumberFormatting(t *testing.T) {
	catalog, err := i18n.Load(fstest.MapFS{}, "", "de")
	if err != nil {
		t.Fatal(err)
	}
	german, english := catalog.Translator("de"), catalog.Translator("en")
	cases := map[int64]string{0: "0", 999: "999", 1000: "1.000", 1234567: "1.234.567", -12345: "-12.345"}
	for value, want := range cases {
		if got := formatCount(german, value); got != want {
			t.Errorf("formatCount(%d) = %q, want %q", value, got, want)
		}
	}
	if got := formatCount(english, 1234567); got != "1,234,567" {
		t.Errorf("english = %q", got)
	}
	if got := formatPercent(german, 12.345); got != "12,3" {
		t.Errorf("formatPercent = %q", got)
	}
}

func TestStatsSeries(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	zone := time.FixedZone("CET", 3600)
	series := buildSeries(start, start.Add(48*time.Hour), []store.HourCount{
		{Hour: start.Add(5 * time.Hour), Allowed: 4, Denied: 1},
		{Hour: start.Add(47 * time.Hour), Allowed: 2},
		{Hour: start.Add(48 * time.Hour), Allowed: 9},
	}, zone)
	if series.Start != start.Unix() || len(series.Allowed) != 48 || series.Allowed[5] != 4 || series.Denied[5] != 1 ||
		series.Allowed[47] != 2 || len(series.Offsets) != 1 || series.Offsets[0] != [2]int64{start.Unix(), 3600} {
		t.Fatalf("series = %+v", series)
	}
}
