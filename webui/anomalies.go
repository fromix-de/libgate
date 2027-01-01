package webui

import (
	"slices"

	"github.com/fromix-de/libgate/anomaly"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/store"
)

// AnomalyTile is an indicator prepared for display.
type AnomalyTile struct {
	Key     string
	Enabled bool
	Alert   bool
	Hosts   []AnomalyHost
	Handled []AnomalyHost // acknowledged or muted
}

type AnomalyHost struct {
	Indicator string
	Name      string
	Address   string
	ClientID  int64
	Text      string
	Reaction  store.AnomalyReaction // set for handled hosts
	// Blocks is set when the indicator counts blocked requests, so that
	// the host's open blocks are worth a look.
	Blocks bool
}

// anomalyContext is one flagged host with the page, for the template that
// lists it with its reactions.
type anomalyContext struct {
	Page Page
	Host AnomalyHost
}

// OverviewState sums up the overview in one sentence: flagged hosts first,
// then open tasks.
func OverviewState(translator i18n.Translator, hosts, tasks int) (string, string) {
	switch {
	case hosts > 0 && tasks > 0:
		return "alert", translator.T("overview.state.both",
			translator.T("overview.state.hosts", hosts),
			translator.T("overview.state.tasks", tasks))
	case hosts > 0:
		return "alert", translator.T("overview.state.hosts", hosts)
	case tasks > 0:
		return "tasks", translator.T("overview.state.quiet", translator.T("overview.state.tasks", tasks))
	}
	return "calm", translator.T("overview.state.calm")
}

// maxTileHosts limits the hosts listed in one tile.
const maxTileHosts = 10

// Watch is the state of the anomaly indicators on the overview, for the
// template "watch". Pages embed it.
type Watch struct {
	Tiles  []AnomalyTile
	Alerts int
	// Handled are the acknowledged and muted hosts of all indicators; the
	// overview lists them collapsed, below the open findings.
	Handled []AnomalyHost
	// AlertHosts counts the distinct flagged hosts.
	AlertHosts int
	// NoData is set by the product while no traffic has been recorded at
	// all; the overview then explains that the checks need traffic.
	NoData bool
}

// WatchText supplies the texts of a product for the indicators.
type WatchText struct {
	// Describe explains why the indicator key flagged a host.
	Describe func(translator i18n.Translator, key string, detail []string) string
	// Blocks are the indicators that count blocked events; their findings
	// link to the host's open blocks.
	Blocks []string
}

// NewWatch prepares indicators for display.
func NewWatch(translator i18n.Translator, indicators []anomaly.Indicator, text WatchText) Watch {
	var watch Watch
	flagged := map[string]struct{}{}
	for _, indicator := range indicators {
		tile := AnomalyTile{Key: indicator.Key, Enabled: indicator.Enabled, Alert: indicator.Alert(),
			Hosts: tileHosts(translator, text, indicator.Key, indicator.Hosts), Handled: tileHosts(translator, text, indicator.Key, indicator.Handled)}
		watch.Tiles = append(watch.Tiles, tile)
		watch.Handled = append(watch.Handled, tile.Handled...)
		if tile.Alert {
			watch.Alerts++
		}
		for _, host := range indicator.Hosts {
			flagged[host.Address] = struct{}{}
		}
	}
	watch.AlertHosts = len(flagged)
	return watch
}

// Clear returns the keys of the switched-on indicators without a finding.
func (w Watch) Clear() []string {
	var keys []string
	for _, tile := range w.Tiles {
		if tile.Enabled && !tile.Alert {
			keys = append(keys, tile.Key)
		}
	}
	return keys
}

// Off returns the keys of the switched-off indicators.
func (w Watch) Off() []string {
	var keys []string
	for _, tile := range w.Tiles {
		if !tile.Enabled {
			keys = append(keys, tile.Key)
		}
	}
	return keys
}

// tileHosts describes at most maxTileHosts hosts of one indicator.
func tileHosts(translator i18n.Translator, text WatchText, key string, hosts []anomaly.Host) []AnomalyHost {
	var result []AnomalyHost
	for _, host := range hosts[:min(len(hosts), maxTileHosts)] {
		result = append(result, AnomalyHost{Indicator: key, Name: host.Name, Address: host.Address, ClientID: host.ClientID,
			Text: text.Describe(translator, key, host.Detail), Reaction: host.Reaction,
			Blocks: slices.Contains(text.Blocks, key)})
	}
	return result
}
