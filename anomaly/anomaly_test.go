package anomaly

import (
	"slices"
	"testing"
	"time"

	"github.com/fromix-de/libgate/store"
)

const (
	fanOutKey      = "fan_out"
	silentHostsKey = "silent_hosts"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func indicator(t *testing.T, indicators []Indicator, key string) Indicator {
	t.Helper()
	for _, indicator := range indicators {
		if indicator.Key == key {
			return indicator
		}
	}
	t.Fatalf("no indicator %s", key)
	return Indicator{}
}

func TestApplyReactions(t *testing.T) {
	flagged := func() []Indicator {
		return []Indicator{
			{Key: fanOutKey, Enabled: true, Hosts: []Host{{Address: "203.0.113.1"}, {Address: "203.0.113.2"}, {Address: "203.0.113.3"}, {Address: "203.0.113.4"}}},
			{Key: silentHostsKey, Enabled: true},
		}
	}
	reactions := []store.AnomalyReaction{
		{ID: 1, Indicator: fanOutKey, Address: "203.0.113.1", Kind: store.ReactionAck},
		{ID: 2, Indicator: fanOutKey, Address: "203.0.113.2", Kind: store.ReactionMute, ExpiresAt: now.Add(time.Hour)},
		{ID: 3, Indicator: fanOutKey, Address: "203.0.113.3", Kind: store.ReactionExclude},
		// Expired: the host is open again.
		{ID: 4, Indicator: fanOutKey, Address: "203.0.113.4", Kind: store.ReactionMute, ExpiresAt: now.Add(-time.Minute)},
		// The host is no longer flagged: the acknowledgement ends.
		{ID: 5, Indicator: silentHostsKey, Address: "203.0.113.1", Kind: store.ReactionAck},
		// Exclusions and mutes stay, even without a finding.
		{ID: 6, Indicator: silentHostsKey, Address: "203.0.113.2", Kind: store.ReactionExclude},
	}
	result, settled := Apply(flagged(), reactions, now)
	fanOut := indicator(t, result, fanOutKey)
	if len(fanOut.Hosts) != 1 || fanOut.Hosts[0].Address != "203.0.113.4" || !fanOut.Alert() {
		t.Errorf("open = %+v", fanOut.Hosts)
	}
	if len(fanOut.Handled) != 2 || fanOut.Handled[0].Reaction.ID != 1 || fanOut.Handled[1].Reaction.ID != 2 {
		t.Errorf("handled = %+v", fanOut.Handled)
	}
	if !slices.Equal(settled, []int64{5}) {
		t.Errorf("settled = %v", settled)
	}
	// A mute wins over an acknowledgement of the same host.
	both := append(reactions[:1:1], store.AnomalyReaction{ID: 7, Indicator: fanOutKey, Address: "203.0.113.1", Kind: store.ReactionMute})
	result, _ = Apply(flagged(), both, now)
	if handled := indicator(t, result, fanOutKey).Handled; len(handled) != 1 || handled[0].Reaction.ID != 7 {
		t.Errorf("mute and ack = %+v", handled)
	}
	// Only acknowledged hosts: no alert.
	only := []Indicator{{Key: fanOutKey, Enabled: true, Hosts: []Host{{Address: "203.0.113.1"}}}}
	if result, _ = Apply(only, reactions, now); indicator(t, result, fanOutKey).Alert() {
		t.Error("acknowledged host still alerts")
	}
}
