package webui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/validate"
)

// handleAnomalyReaction stores a reaction to a host flagged by an anomaly
// indicator: acknowledge it, mute it for a while or exclude the host from
// the indicator.
func (s *Server) handleAnomalyReaction(w http.ResponseWriter, r *http.Request) {
	back := BackTo(r, "/")
	reaction, err := s.parseAnomalyReaction(r)
	if err == nil {
		err = Change(s, r, s.Store.InTx, "anomaly."+reaction.Kind, func(ctx context.Context, q store.Queries) (string, error) {
			return describeReaction(reaction), q.PutAnomalyReaction(ctx, reaction)
		})
	}
	s.Answer(w, r, back, err, "anomaly_"+reaction.Kind)
}

// parseAnomalyReaction reads indicator, address, kind, note and, for
// muting and exclusion, the lifetime fields. Muting needs an end.
func (s *Server) parseAnomalyReaction(r *http.Request) (store.AnomalyReaction, error) {
	now := s.Now()
	reaction := store.AnomalyReaction{Indicator: r.PostFormValue("indicator"), Kind: r.PostFormValue("kind"),
		CreatedBy: CurrentUser(r).Username, CreatedAt: now}
	if !slices.Contains(s.Product.Indicators, reaction.Indicator) {
		return store.AnomalyReaction{}, ErrInvalidInput
	}
	address, err := validate.IPAddress(r.PostFormValue("address"))
	if err != nil {
		return store.AnomalyReaction{}, err
	}
	reaction.Address = address.String()
	if reaction.Note, err = validate.Text(strings.TrimSpace(r.PostFormValue("note")), 200); err != nil {
		return store.AnomalyReaction{}, err
	}
	switch reaction.Kind {
	case store.ReactionAck:
	case store.ReactionMute, store.ReactionExclude:
		if reaction.ExpiresAt, err = s.ParseExpiry(r, now); err != nil {
			return store.AnomalyReaction{}, err
		}
		if reaction.Kind == store.ReactionMute && reaction.ExpiresAt.IsZero() {
			return store.AnomalyReaction{}, ErrInvalidTTL
		}
	default:
		return store.AnomalyReaction{}, ErrInvalidInput
	}
	return reaction, nil
}

// handleDeleteAnomalyReaction withdraws a reaction; the host is reported
// again while the indicator flags it.
func (s *Server) handleDeleteAnomalyReaction(w http.ResponseWriter, r *http.Request, id int64) {
	err := Change(s, r, s.Store.InTx, "anomaly.reaction.delete", func(ctx context.Context, q store.Queries) (string, error) {
		reaction, err := q.DeleteAnomalyReaction(ctx, id, s.Now())
		return describeReaction(reaction), err
	})
	s.Answer(w, r, BackTo(r, "/"), err, "anomaly_reaction_removed")
}

// ReactionList is a table of reactions with the page, for the template
// reactionrows.
type ReactionList struct {
	Page      Page
	Reactions []store.AnomalyReaction
	WithHost  bool // show the host column
	ReturnTo  string
}

func describeReaction(reaction store.AnomalyReaction) string {
	lifetime := DescribeExpiry(reaction.ExpiresAt)
	if reaction.Kind == store.ReactionAck {
		lifetime = "until=flagged"
	}
	return fmt.Sprintf("%s indicator=%s address=%s %s", reaction.Kind, reaction.Indicator, reaction.Address, lifetime)
}

// AnomalySettings is the data of the settings tab "anomalies".
type AnomalySettings[V any] struct {
	Values   V
	Defaults V // standard of the advanced settings
	// Exclusions are the hosts taken out of an indicator.
	Exclusions []store.AnomalyReaction
}

// AnomalyTab returns the settings tab with the thresholds of the indicators.
// parse reads them from the form.
func AnomalyTab[V settings.ProductSettings[V, C], C settings.ProductConfig](s *Server, live *settings.Live[V, C],
	parse func(r *http.Request, values *V) error) SettingsTab {
	page := func(r *http.Request, values V) (any, error) {
		exclusions, err := s.exclusions(r.Context())
		return AnomalySettings[V]{Values: values, Defaults: live.Defaults(), Exclusions: exclusions}, err
	}
	return SettingsTab{
		Load: func(r *http.Request) (any, error) { return page(r, live.Values()) },
		Save: func(r *http.Request) (any, error) {
			values := live.Values()
			err := parse(r, &values)
			if err == nil {
				values, err = SaveSettings(s, r, live, values)
			}
			data, loadErr := page(r, values)
			return data, errors.Join(err, loadErr)
		},
	}
}

// exclusions returns the hosts taken out of an indicator.
func (s *Server) exclusions(ctx context.Context) ([]store.AnomalyReaction, error) {
	reactions, err := s.Store.Q().ListAnomalyReactions(ctx, s.Now())
	return slices.DeleteFunc(reactions, func(r store.AnomalyReaction) bool { return r.Kind != store.ReactionExclude }), err
}
