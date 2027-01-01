package webui

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/module"
)

// Every page shows the counts of the side menu. Those of the product are read
// at most every badgeAge. The open steps of the commissioning need the states
// of all settings and change rarely: the pages reuse them for setupBadgeAge, and every view of the checklist or the start page renews them.
const (
	badgeAge      = 30 * time.Second
	setupBadgeAge = 5 * time.Minute
)

// cached is a value that is reused for a while.
type cached[T any] struct {
	mu    sync.Mutex
	at    time.Time
	value T
}

// get returns the value unless it is older than age.
func (c *cached[T]) get(now time.Time, age time.Duration) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.value, !c.at.IsZero() && now.Sub(c.at) < age
}

func (c *cached[T]) set(now time.Time, value T) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at, c.value = now, value
}

// forget makes the next page read the value again.
func (c *cached[T]) forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = time.Time{}
}

// productBadges returns the counts of the product; when they cannot be read,
// the last ones.
func (s *Server) productBadges(ctx context.Context) map[string]NavBadge {
	if s.extension.NavBadges == nil {
		return nil
	}
	badges, fresh := s.badges.get(s.Now(), badgeAge)
	if fresh {
		return badges
	}
	current, err := s.extension.NavBadges(ctx)
	if err != nil {
		s.Logger.Warn("counting the open tasks failed", "error", err)
		return badges
	}
	s.badges.set(s.Now(), current)
	return current
}

// navBadges counts what waits on the pages of the side menu: the product
// counts its own pages, the core the open steps of the commissioning and the
// changes of the settings that are not activated or confirmed.
func (s *Server) navBadges(r *http.Request) map[string]NavBadge {
	badges := map[string]NavBadge{}
	maps.Copy(badges, s.productBadges(r.Context()))
	if badge := s.networkBadge(r.Context()); badge.Count > 0 {
		badges[networksPath] = badge
	}
	if user := CurrentUser(r); user.MayReadSettings() {
		if badge := s.setupBadge(r); badge.Count > 0 {
			badges[setupPath] = badge
		}
		count, _, err := s.DraftSummary(r)
		if err != nil {
			count = 0
		}
		confirm := user.MayManageSystem() && !s.waiting().IsZero()
		if level := "soon"; count > 0 || confirm {
			if confirm {
				count, level = count+1, "act"
			}
			badges["/settings"] = NavBadge{Count: count, Level: level}
		}
	}
	return badges
}

// waiting returns the deadline of a change that waits for its confirmation,
// or the zero time.
func (s *Server) waiting() time.Time {
	if t := s.Modules.Waiting(); t.After(s.Now()) {
		return t
	}
	return time.Time{}
}

// DraftSummary returns the number of changes of the settings the user can
// activate and who saved them, for the overview of a product.
func (s *Server) DraftSummary(r *http.Request) (int, string, error) {
	entries, err := s.ownDraft(r)
	if err != nil {
		return 0, "", err
	}
	var authors []string
	for _, e := range entries {
		if !slices.Contains(authors, e.Author) {
			authors = append(authors, e.Author)
		}
	}
	return len(entries), strings.Join(authors, ", "), nil
}

// StatusList is the data of the template "statuslist": the tiles of the
// settings overview as a short list of states, warnings first. A product
// shows it in its overview and lists the warnings as tasks.
type StatusList struct {
	L     i18n.Translator
	Tiles []module.Tile
}

// Warnings counts the tiles that need attention.
func (l StatusList) Warnings() int {
	n := 0
	for _, t := range l.Tiles {
		if t.Status == "warn" {
			n++
		}
	}
	return n
}

// SettingsStatus returns the states of the settings for the overview of a
// product; only for users who may read the settings.
func (s *Server) SettingsStatus(r *http.Request) StatusList {
	list := StatusList{L: s.Renderer.Translator(r)}
	if !CurrentUser(r).MayReadSettings() {
		return list
	}
	list.Tiles = s.settingsTiles(r)
	slices.SortStableFunc(list.Tiles, func(a, b module.Tile) int {
		return statusRank(a.Status) - statusRank(b.Status)
	})
	return list
}

func statusRank(status string) int {
	switch status {
	case "warn":
		return 0
	case "off":
		return 2
	}
	return 1
}
