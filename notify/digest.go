// Package notify sends the daily summary of new hosts, anomalies and system
// events by e-mail.
package notify

import (
	"context"
	"time"

	"github.com/fromix-de/libgate/anomaly"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
)

// Source supplies the product's part of the summary. Every product has new
// hosts, anomaly indicators and system events; what the last two are and how
// they are described is up to the product.
type Source interface {
	// Indicators evaluates the anomaly indicators for the window that ends
	// at end, without the reactions of the administrators.
	Indicators(ctx context.Context, end time.Time) ([]anomaly.Indicator, error)
	// DescribeHost explains why the indicator key flagged host.
	DescribeHost(t i18n.Translator, key string, host anomaly.Host) string
	// DescribeEvent returns the text of a system event. formatTime writes a
	// time as in the rest of the e-mail.
	DescribeEvent(t i18n.Translator, event store.SystemEvent, formatTime func(time.Time) string) string
	// Example returns example events for the preview and the test e-mail.
	Example(end time.Time) ([]Finding, []store.SystemEvent)
}

// Finding is a host flagged by one anomaly indicator.
type Finding struct {
	Key  string
	Host anomaly.Host
}

// Digest holds the selected events of one period.
type Digest struct {
	Start, End time.Time
	NewHosts   []store.Client
	Anomalies  []Finding
	System     []store.SystemEvent
}

// Count returns the number of events.
func (d Digest) Count() int {
	return len(d.NewHosts) + len(d.Anomalies) + len(d.System)
}

// Collect gathers the selected events of the period [start, end). The
// anomaly indicators look at the window before end.
func Collect(ctx context.Context, q store.Queries, source Source, selected func(event string) bool, start, end time.Time) (Digest, error) {
	digest := Digest{Start: start, End: end}
	if selected(settings.EventNewHosts) {
		clients, err := q.ListClients(ctx)
		if err != nil {
			return digest, err
		}
		for _, client := range clients {
			if !client.CreatedAt.Before(start) && client.CreatedAt.Before(end) {
				digest.NewHosts = append(digest.NewHosts, client)
			}
		}
	}
	indicators, err := source.Indicators(ctx, end)
	if err != nil {
		return digest, err
	}
	// Acknowledged, muted and excluded hosts are not reported.
	reactions, err := q.ListAnomalyReactions(ctx, end)
	if err != nil {
		return digest, err
	}
	indicators, _ = anomaly.Apply(indicators, reactions, end)
	for _, indicator := range indicators {
		if !selected(indicator.Key) {
			continue
		}
		for _, host := range indicator.Hosts {
			digest.Anomalies = append(digest.Anomalies, Finding{Key: indicator.Key, Host: host})
		}
	}
	events, err := q.SystemEvents(ctx, start, end)
	if err != nil {
		return digest, err
	}
	for _, event := range events {
		if selected(event.Kind) {
			digest.System = append(digest.System, event)
		}
	}
	return digest, nil
}
