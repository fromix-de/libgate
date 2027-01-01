package webui

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/store"
)

const (
	dateLayout = "2006-01-02"
	// hourLayout is a range boundary with hour precision, as the zoomable
	// timeline writes it into the URL.
	hourLayout = "2006-01-02T15:04"
	// chartHeight is the height of the timeline in SVG user units.
	chartHeight = 100.0
	// chartSlot is the width of one bar slot in SVG user units.
	chartSlot = 10.0
	// dailyAfter is the range length above which the timeline shows days.
	dailyAfter = 72 * time.Hour
)

// StatsPage is the common part of the statistics page, for the templates
// statshead, timeline, shares and toplists. Pages embed it.
type StatsPage struct {
	Ranges        []RangeChoice
	Range         StatsRange
	InvalidRange  bool
	RetentionDays int
	Today         string
	// HasData tells whether the period has any events.
	HasData bool
	Allowed SeriesChart
	Denied  SeriesChart
	Shares  []ShareBar
	Lists   []TopList
}

// NewStatsPage reads the period from the request.
func (s *Server) NewStatsPage(r *http.Request, now time.Time) StatsPage {
	period, valid := s.parseStatsRange(r.URL.Query(), now)
	page := StatsPage{Range: period, InvalidRange: !valid, RetentionDays: s.conf().Stats.RetentionDays,
		Today: now.In(s.Renderer.Location()).Format(dateLayout)}
	translator := s.Renderer.Translator(r)
	for _, length := range s.conf().Stats.Ranges {
		hours := int(length / time.Hour)
		page.Ranges = append(page.Ranges, RangeChoice{Hours: hours, Label: rangeLabel(translator, length), Active: period.Hours == hours})
	}
	return page
}

// SetTimeline draws the charts and returns the number of events.
func (s *Server) SetTimeline(page *StatsPage, hours []store.HourCount) int64 {
	page.Allowed, page.Denied = s.buildCharts(page.Range, hours)
	var total int64
	for _, hour := range hours {
		total += hour.Allowed + hour.Denied
	}
	return total
}

// StatsRange is the validated period [From, To) of the dashboard.
type StatsRange struct {
	From, To time.Time
	Hours    int    // selected quick range, 0 for a custom range
	FromDate string // custom range as shown in the form (inclusive)
	ToDate   string
	Daily    bool
}

// RangeChoice is a quick range of the statistics page.
type RangeChoice struct {
	Hours  int
	Label  string
	Active bool
}

// StatRow is one prepared row of a top list.
type StatRow struct {
	Name     string
	Sub      string
	Link     string
	Value    int64
	Denied   int64
	Percent  float64 // share of all (or, in blocked lists, of all blocked) requests
	BarWidth float64 // 0–100, relative to the largest row of the list
	// AllowedWidth and DeniedWidth split BarWidth in lists with ShowDeny.
	AllowedWidth float64
	DeniedWidth  float64
}

// TopList is a ranked table of the statistics page.
type TopList struct {
	TitleKey  string
	ColumnKey string
	ValueKey  string
	ShowDeny  bool
	Rows      []StatRow
}

// seriesContext hands one series chart to its template.
type seriesContext struct {
	Page     Page
	Chart    SeriesChart
	Class    string
	LabelKey string
}

type listContext struct {
	Page Page
	List TopList
}

// SeriesBar is one column of a series chart, in SVG user units.
type SeriesBar struct {
	X, Y, Width, Height float64
	Label               string
	Value               int64
}

// SeriesChart is one measure over time with its own scale. Ticks are the
// labels of the grid lines from top to bottom; the lines are evenly spaced.
type SeriesChart struct {
	Bars    []SeriesBar
	Width   float64
	Height  float64
	Ticks   []int64
	GridY   []float64
	XLabels []string
	Max     int64
}

// SharePart is one segment of a share bar; X and Width are percent.
type SharePart struct {
	Label   string
	Mono    bool
	Value   int64
	Percent float64
	Class   string
	X       float64
	Width   float64
}

// ShareBar shows how a whole splits into at most five parts.
type ShareBar struct {
	TitleKey string
	SubKey   string
	Total    int64
	Parts    []SharePart
	Info     string // explanation behind an information button, one paragraph a line
}

// WithInfo adds an explanation of the parts; "" adds none.
func (b ShareBar) WithInfo(text string) ShareBar {
	b.Info = text
	return b
}

// parseStatsRange reads ?range=<hours> or ?from=…&to=… (dates or hours).
// An invalid selection falls back to the first configured range.
func (s *Server) parseStatsRange(query url.Values, now time.Time) (StatsRange, bool) {
	if query.Get("from") != "" || query.Get("to") != "" {
		if period, ok := s.customRange(query.Get("from"), query.Get("to")); ok {
			return period, true
		}
		return s.quickRange(s.conf().Stats.Ranges[0], now), false
	}
	if text := query.Get("range"); text != "" {
		hours, err := strconv.Atoi(text)
		for _, length := range s.conf().Stats.Ranges {
			if err == nil && time.Duration(hours)*time.Hour == length {
				return s.quickRange(length, now), true
			}
		}
		return s.quickRange(s.conf().Stats.Ranges[0], now), false
	}
	return s.quickRange(s.conf().Stats.Ranges[0], now), true
}

// quickRange covers the last length, ending with the current hour.
func (s *Server) quickRange(length time.Duration, now time.Time) StatsRange {
	end := now.Truncate(time.Hour).Add(time.Hour)
	start := end.Add(-length)
	location := s.Renderer.Location()
	return StatsRange{
		From: start, To: end, Hours: int(length / time.Hour), Daily: length > dailyAfter,
		FromDate: start.In(location).Format(dateLayout), ToDate: now.In(location).Format(dateLayout),
	}
}

// customRange covers fromText to toText in the configured time zone. Dates
// (2006-01-02) select whole days, the end day included; hours
// (2006-01-02T15:04) select [from, to) and are rounded down to the hour.
func (s *Server) customRange(fromText, toText string) (StatsRange, bool) {
	location := s.Renderer.Location()
	from, fromIsDate, err := parseRangeBound(fromText, location)
	if err != nil {
		return StatsRange{}, false
	}
	to, toIsDate, err := parseRangeBound(toText, location)
	if err != nil {
		return StatsRange{}, false
	}
	if toIsDate {
		to = to.AddDate(0, 0, 1)
	}
	if !to.After(from) || to.After(from.AddDate(0, 0, s.conf().Stats.RetentionDays)) {
		return StatsRange{}, false
	}
	period := StatsRange{From: from, To: to, Daily: to.Sub(from) > dailyAfter,
		FromDate: from.Format(dateLayout), ToDate: to.Add(-time.Hour).Format(dateLayout)}
	if fromIsDate && toIsDate {
		period.FromDate, period.ToDate = fromText, toText
	}
	return period, true
}

// parseRangeBound reads a date or an hour in location and reports whether
// it was a date.
func parseRangeBound(text string, location *time.Location) (time.Time, bool, error) {
	if day, err := time.ParseInLocation(dateLayout, text, location); err == nil {
		return day, true, nil
	}
	hour, err := time.ParseInLocation(hourLayout, text, location)
	if err != nil {
		return time.Time{}, false, err
	}
	return hour.Truncate(time.Hour), false, nil
}

// RankedRows fills values, shares of total and bar widths.
func RankedRows(counts []store.StatsCount, total int64, denied bool) []StatRow {
	rows := make([]StatRow, len(counts))
	var largest int64
	for index, count := range counts {
		value := count.Requests
		if denied {
			value = count.Denied
		}
		rows[index] = StatRow{Value: value, Denied: count.Denied, Percent: Percent(value, total)}
		largest = max(largest, value)
	}
	for index := range rows {
		if largest > 0 {
			row := &rows[index]
			row.BarWidth = float64(row.Value) * 100 / float64(largest)
			if !denied {
				row.DeniedWidth = float64(row.Denied) * 100 / float64(largest)
				row.AllowedWidth = row.BarWidth - row.DeniedWidth
			}
		}
	}
	return rows
}

// ShareParts is the number of named parts of a share bar; the rest is
// summed up as "other".
const ShareParts = 4

// shareClasses are the colour slots of named parts, in fixed order.
var shareClasses = []string{"c1", "c2", "c3", "c4"}

// TopParts names the largest counts and sums up the rest of total.
func TopParts(counts []store.StatsCount, total int64) []SharePart {
	parts := make([]SharePart, 0, len(counts)+1)
	var named int64
	for index, count := range counts {
		if index >= ShareParts {
			break
		}
		parts = append(parts, SharePart{Label: count.Key, Mono: true, Value: count.Requests, Class: shareClasses[index]})
		named += count.Requests
	}
	if rest := total - named; rest > 0 {
		parts = append(parts, SharePart{Label: "dashboard.other", Value: rest, Class: "other"})
	}
	return parts
}

// MakeShare computes percentages and segment positions. Parts without a
// value are dropped.
func MakeShare(titleKey, subKey string, parts []SharePart) ShareBar {
	bar := ShareBar{TitleKey: titleKey, SubKey: subKey}
	for _, part := range parts {
		bar.Total += part.Value
	}
	x := 0.0
	for _, part := range parts {
		if part.Value <= 0 || bar.Total == 0 {
			continue
		}
		part.Percent = Percent(part.Value, bar.Total)
		part.X, part.Width = x, part.Percent
		x += part.Width
		bar.Parts = append(bar.Parts, part)
	}
	return bar
}

// Percent returns the share of part in total.
func Percent(part, total int64) float64 {
	if total == 0 {
		return 0
	}
	return float64(part) * 100 / float64(total)
}

// chartTicks is the number of grid steps above the base line.
const chartTicks = 3

// buildCharts turns hourly counts into two column charts with their own
// scale, one per hour or per local day: allowed and denied requests.
// Periods without requests get empty columns.
func (s *Server) buildCharts(period StatsRange, hours []store.HourCount) (SeriesChart, SeriesChart) {
	location := s.Renderer.Location()
	bucketOf := func(t time.Time) time.Time {
		if period.Daily {
			local := t.In(location)
			return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
		}
		return t.Truncate(time.Hour)
	}
	type sums struct{ allowed, denied int64 }
	byBucket := map[int64]sums{}
	for _, hour := range hours {
		key := bucketOf(hour.Hour).Unix()
		current := byBucket[key]
		byBucket[key] = sums{current.allowed + hour.Allowed, current.denied + hour.Denied}
	}
	format := "02.01. 15:04"
	if period.Daily {
		format = "02.01."
	}
	var labels []string
	var allowed, denied []int64
	for bucket := bucketOf(period.From); bucket.Before(period.To); {
		labels = append(labels, bucket.In(location).Format(format))
		allowed = append(allowed, byBucket[bucket.Unix()].allowed)
		denied = append(denied, byBucket[bucket.Unix()].denied)
		if period.Daily {
			bucket = bucket.AddDate(0, 0, 1)
		} else {
			bucket = bucket.Add(time.Hour)
		}
	}
	return seriesFrom(labels, allowed), seriesFrom(labels, denied)
}

func seriesFrom(labels []string, values []int64) SeriesChart {
	chart := SeriesChart{Height: chartHeight, Width: float64(len(values)) * chartSlot}
	for _, value := range values {
		chart.Max = max(chart.Max, value)
	}
	step := niceStep(chart.Max)
	top := step * chartTicks
	for tick := chartTicks; tick >= 0; tick-- {
		chart.Ticks = append(chart.Ticks, step*int64(tick))
		chart.GridY = append(chart.GridY, chartHeight-chartHeight*float64(tick)/chartTicks)
	}
	for index, value := range values {
		bar := SeriesBar{X: float64(index)*chartSlot + 1.5, Width: chartSlot - 3, Label: labels[index], Value: value}
		bar.Height = chartHeight * float64(value) / float64(top)
		bar.Y = chartHeight - bar.Height
		chart.Bars = append(chart.Bars, bar)
	}
	chart.XLabels = axisLabels(labels)
	return chart
}

// niceStep returns a round grid step so that chartTicks steps cover largest:
// 1, 2 or 5 times a power of ten, at least 1.
func niceStep(largest int64) int64 {
	need := (largest + chartTicks - 1) / chartTicks
	for power := int64(1); ; power *= 10 {
		for _, factor := range []int64{1, 2, 5} {
			if step := factor * power; step >= need {
				return max(step, 1)
			}
		}
	}
}

// axisLabels picks five evenly spaced labels, or all when there are fewer.
func axisLabels(labels []string) []string {
	const count = 5
	if len(labels) <= count {
		return labels
	}
	picked := make([]string, 0, count)
	for index := range count {
		picked = append(picked, labels[index*(len(labels)-1)/(count-1)])
	}
	return picked
}

// rangeLabel names a quick range, e.g. "Last 24 hours" or "Last 7 days".
func rangeLabel(translator i18n.Translator, length time.Duration) string {
	if length <= dailyAfter || length%(24*time.Hour) != 0 {
		return translator.T("dashboard.range_hours", int(length/time.Hour))
	}
	return translator.T("dashboard.range_days", int(length/(24*time.Hour)))
}

// formatCount groups the digits of n with the separator of the language.
func formatCount(translator i18n.Translator, n int64) string {
	digits := strconv.FormatInt(n, 10)
	sign := ""
	if strings.HasPrefix(digits, "-") {
		sign, digits = "-", digits[1:]
	}
	separator := translator.T("number.group")
	var builder strings.Builder
	for index, digit := range digits {
		if index > 0 && (len(digits)-index)%3 == 0 {
			builder.WriteString(separator)
		}
		builder.WriteRune(digit)
	}
	return sign + builder.String()
}

// formatPercent renders a share with one decimal and the decimal mark of
// the language.
func formatPercent(translator i18n.Translator, value float64) string {
	return strings.Replace(fmt.Sprintf("%.1f", value), ".", translator.T("number.decimal"), 1)
}
