package webui

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/store"
)

// The day chart of the start page shows the traffic of the current day by
// hour of the local time: accepted events rise above the base line, denied
// ones hang below it on a scale of their own, so that a few of them remain
// visible. A dashed line is the mean of the accepted events of the same
// hour over the previous days that have data.

const (
	// dayPastDays is how many previous days the mean covers at most.
	dayPastDays = 7
	// Geometry of the chart in the units of its view box; the SVG is
	// stretched to the width of the page, the labels are HTML.
	dayBarWidth = 40.0
	dayBarInset = 7.0
	dayUp       = 70.0 // height of the accepted events
	dayDown     = 26.0 // height of the denied events
)

// DayHour is one hour of the chart.
type DayHour struct {
	Hour             int
	Allowed, Denied  int64
	X, W, AY, AH, BH float64
	// Later marks the hours of the day still to come.
	Later bool
}

// DayChart is the data of the template "dayband".
type DayChart struct {
	Hours         []DayHour
	Total, Denied int64
	DeniedPercent float64
	// Avg are the points of the mean line; empty without previous data.
	Avg  string
	NowX float64
	// Compare is the change of the events so far against the mean of the
	// previous days up to the same time, in percent; HasCompare is false
	// without previous data.
	Compare    float64
	HasCompare bool
	// Trend says how the day compares: "above", "below" or, within one
	// percent, "equal"; CompareAbs is the amount of the change.
	Trend      string
	CompareAbs float64
}

// buildDay builds the chart from the hours of today and of the previous
// days, both as returned by a Timeline.
func buildDay(today, past []store.HourCount, loc *time.Location, now time.Time) *DayChart {
	now = now.In(loc)
	chart := &DayChart{}
	var allowed, denied [24]int64
	for _, count := range today {
		hour := count.Hour.In(loc).Hour()
		allowed[hour] += count.Allowed
		denied[hour] += count.Denied
		chart.Total += count.Allowed + count.Denied
		chart.Denied += count.Denied
	}
	chart.DeniedPercent = Percent(chart.Denied, chart.Total)

	// mean holds the accepted events for the line, total all events for
	// the comparison.
	var mean, total [24]float64
	days := map[string]struct{}{}
	for _, count := range past {
		local := count.Hour.In(loc)
		days[local.Format(time.DateOnly)] = struct{}{}
		mean[local.Hour()] += float64(count.Allowed)
		total[local.Hour()] += float64(count.Allowed + count.Denied)
	}
	if len(days) > 0 {
		for hour := range mean {
			mean[hour] /= float64(len(days))
			total[hour] /= float64(len(days))
		}
	}

	top, bottom := 1.0, int64(1)
	for hour := range 24 {
		top = max(top, float64(allowed[hour]), mean[hour])
		bottom = max(bottom, denied[hour])
	}
	current := now.Hour()
	for hour := range 24 {
		bar := DayHour{Hour: hour, Allowed: allowed[hour], Denied: denied[hour],
			X: float64(hour)*dayBarWidth + dayBarInset, W: dayBarWidth - 2*dayBarInset, Later: hour > current}
		bar.AH = float64(allowed[hour]) / top * dayUp
		bar.AY = dayUp - bar.AH
		if denied[hour] > 0 {
			bar.BH = max(2, float64(denied[hour])/float64(bottom)*dayDown)
		}
		chart.Hours = append(chart.Hours, bar)
	}
	fraction := float64(now.Minute()*60+now.Second()) / 3600
	chart.NowX = (float64(current) + fraction) * dayBarWidth

	if len(days) == 0 {
		return chart
	}
	var points []string
	expected := 0.0
	for hour := range 24 {
		y := strconv.FormatFloat(dayUp-mean[hour]/top*dayUp, 'f', 1, 64)
		points = append(points, strconv.FormatFloat(float64(hour)*dayBarWidth, 'f', 1, 64)+","+y,
			strconv.FormatFloat(float64(hour+1)*dayBarWidth, 'f', 1, 64)+","+y)
		switch {
		case hour < current:
			expected += total[hour]
		case hour == current:
			expected += total[hour] * fraction
		}
	}
	chart.Avg = strings.Join(points, " ")
	if expected > 0 {
		chart.Compare = (float64(chart.Total)/expected - 1) * 100
		chart.HasCompare = true
		chart.CompareAbs = math.Abs(chart.Compare)
		switch {
		case chart.CompareAbs < 1:
			chart.Trend = "equal"
		case chart.Compare > 0:
			chart.Trend = "above"
		default:
			chart.Trend = "below"
		}
	}
	return chart
}

// loadDay reads the hours of the current local day and of the days before.
func (s *Server) loadDay(ctx context.Context) (*DayChart, error) {
	now, loc := s.Now(), s.Renderer.Location()
	local := now.In(loc)
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	today, err := s.extension.Timeline(ctx, midnight, now)
	if err != nil {
		return nil, err
	}
	past, err := s.extension.Timeline(ctx, midnight.AddDate(0, 0, -dayPastDays), midnight)
	if err != nil {
		return nil, err
	}
	return buildDay(today, past, loc, now), nil
}
