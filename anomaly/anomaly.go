// Package anomaly holds the product independent part of the anomaly
// indicators: the form of their results and the reactions of administrators
// to flagged hosts. The indicators themselves belong to the product.
package anomaly

import (
	"context"
	"time"

	"github.com/fromix-de/libgate/store"
)

// Window is the period the indicators look at.
const Window = 24 * time.Hour

// Host is a flagged host with the value that triggered the indicator.
type Host struct {
	Address  string
	Name     string
	ClientID int64
	// Value is a number for sorting; Detail explains it (destinations,
	// hours, ...).
	Value  float64
	Detail []string
	// Reaction is the acknowledgement or muting of a handled host.
	Reaction store.AnomalyReaction
}

// Indicator is the result of one check. Hosts are the open findings,
// Handled the acknowledged or muted ones (see Apply).
type Indicator struct {
	Key     string
	Enabled bool
	Hosts   []Host
	Handled []Host
}

// Alert reports whether at least one host is flagged and not handled.
func (i Indicator) Alert() bool { return len(i.Hosts) > 0 }

// finding identifies a host flagged by one indicator.
type finding struct {
	indicator string
	address   string
}

// Apply sorts the flagged hosts by the reactions active at now: excluded
// hosts are dropped, muted and acknowledged hosts move to Handled. It
// returns the ids of acknowledgements whose host is no longer flagged;
// they are settled, so that the host counts as new when it is flagged
// again.
func Apply(indicators []Indicator, reactions []store.AnomalyReaction, now time.Time) ([]Indicator, []int64) {
	byFinding := map[finding]map[string]store.AnomalyReaction{}
	for _, reaction := range reactions {
		if !reaction.Active(now) {
			continue
		}
		key := finding{reaction.Indicator, reaction.Address}
		if byFinding[key] == nil {
			byFinding[key] = map[string]store.AnomalyReaction{}
		}
		byFinding[key][reaction.Kind] = reaction
	}
	flagged := map[finding]bool{}
	for index := range indicators {
		var open, handled []Host
		for _, host := range indicators[index].Hosts {
			key := finding{indicators[index].Key, host.Address}
			flagged[key] = true
			kinds := byFinding[key]
			if _, excluded := kinds[store.ReactionExclude]; excluded {
				continue
			}
			reaction, muted := kinds[store.ReactionMute]
			if !muted {
				reaction, muted = kinds[store.ReactionAck]
			}
			if muted {
				host.Reaction = reaction
				handled = append(handled, host)
			} else {
				open = append(open, host)
			}
		}
		indicators[index].Hosts, indicators[index].Handled = open, handled
	}
	var settled []int64
	for _, reaction := range reactions {
		if reaction.Kind == store.ReactionAck && !flagged[finding{reaction.Indicator, reaction.Address}] {
			settled = append(settled, reaction.ID)
		}
	}
	return indicators, settled
}

// Settle applies the reactions stored in q. Acknowledgements of hosts that
// are no longer flagged and expired reactions are removed.
func Settle(ctx context.Context, q store.Queries, indicators []Indicator, now time.Time) ([]Indicator, error) {
	reactions, err := q.ListAnomalyReactions(ctx, now)
	if err != nil {
		return nil, err
	}
	indicators, settled := Apply(indicators, reactions, now)
	return indicators, q.SettleAnomalyReactions(ctx, settled, now)
}
