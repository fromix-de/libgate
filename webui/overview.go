package webui

import (
	"net/http"
	"strings"
	"time"

	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/module"
)

// The overview of the settings is the page /settings without a tab: a tile
// per area with its current values and a status mark, from the core, the
// product and the modules. A click on a tile opens the page of the area.

// overviewGroup is one block of tiles under a heading of the menu.
type overviewGroup struct {
	LabelKey string
	Tiles    []module.Tile
}

// certificateWarnDays marks a web certificate that expires soon.
const certificateWarnDays = 30

func (s *Server) handleSettingsOverview(w http.ResponseWriter, r *http.Request) {
	tiles := s.settingsTiles(r)
	var groups []overviewGroup
	// The tiles stand in the order of the menu; a tile of a part of a page
	// follows the page.
	_, menu := s.Renderer.settingsMenu(r, "")
	for _, group := range menu {
		var rows []module.Tile
		for _, link := range group.Links {
			for _, tile := range tiles {
				if page, _, _ := strings.Cut(tile.Path, "#"); page == link.Path {
					rows = append(rows, tile)
				}
			}
		}
		groups = append(groups, overviewGroup{LabelKey: group.LabelKey, Tiles: rows})
	}
	s.Renderer.Render(w, r, http.StatusOK, "settingsoverview", "settings.overview", groups)
}

// settingsTiles collects the tiles of the core, the product and the
// modules with their texts translated.
func (s *Server) settingsTiles(r *http.Request) []module.Tile {
	tiles := s.coreTiles(r)
	if s.extension.Tiles != nil {
		tiles = append(tiles, s.extension.Tiles(r)...)
	}
	tiles = append(tiles, s.Modules.SettingsTiles(r)...)
	tr := s.Renderer.Translator(r)
	for i := range tiles {
		for _, text := range tiles[i].Texts {
			tiles[i].Lines = append(tiles[i].Lines, tr.T(text.Key, text.Args...))
		}
	}
	return tiles
}

// coreTiles summarises the settings of the core.
func (s *Server) coreTiles(r *http.Request) []module.Tile {
	values := s.Settings.Common()
	tr := s.Renderer.Translator(r)
	var tiles []module.Tile

	web := module.Tile{Path: settingsPath(TabWeb), TitleKey: "settings.tab.web",
		Lines: config.ListenAddresses(values.Web.Listen)}
	if s.WebCertificates != nil {
		status, err := s.WebCertificates.Status()
		switch {
		case err != nil || status.Cert == nil:
			web.Status, web.StatusKey = "warn", "overview.cert_unreadable"
		default:
			web.Lines = append(web.Lines, tr.T("overview.valid_until", status.Cert.NotAfter.In(s.Renderer.Location()).Format("02.01.2006")))
			left := time.Until(status.Cert.NotAfter)
			switch {
			case left < 0:
				web.Status, web.StatusKey = "warn", "overview.cert_expired"
			case left < certificateWarnDays*24*time.Hour:
				web.Status, web.StatusKey = "warn", "overview.cert_expires"
			case status.SelfSigned:
				web.Status, web.StatusKey = "warn", "overview.self_signed"
			default:
				web.Status, web.StatusKey = "ok", "overview.cert_ok"
			}
		}
	} else {
		web.Status, web.StatusKey = "warn", "overview.plain_http"
	}
	tiles = append(tiles, web)

	if s.Backups != nil {
		b := values.Backup
		backup := module.Tile{Path: settingsPath(TabBackup), TitleKey: "settings.tab.backup"}
		if b.Enabled {
			backup.Lines = append(backup.Lines, tr.T("overview.backup_nightly", b.Time))
		} else {
			backup.Status, backup.StatusKey = "off", "overview.off"
		}
		files, err := s.Backups.List()
		switch {
		case err != nil:
			backup.Status, backup.StatusKey = "warn", "overview.unreadable"
		case len(files) == 0:
			backup.Lines = append(backup.Lines, tr.T("overview.backup_none"))
			if b.Enabled {
				backup.Status, backup.StatusKey = "warn", "overview.backup_missing"
			}
		default:
			latest := files[0]
			for _, f := range files {
				if f.Created.After(latest.Created) {
					latest = f
				}
			}
			backup.Lines = append(backup.Lines, tr.T("overview.backup_latest", latest.Created.In(s.Renderer.Location()).Format("02.01.2006 15:04")))
			if b.Enabled && time.Since(latest.Created) > 48*time.Hour {
				backup.Status, backup.StatusKey = "warn", "overview.backup_old"
			} else if b.Enabled {
				backup.Status, backup.StatusKey = "ok", "overview.current"
			}
		}
		tiles = append(tiles, backup)
	}

	n := values.Notify
	notify := module.Tile{Path: settingsPath(TabNotifications), TitleKey: "settings.tab.notifications"}
	if n.Enabled {
		notify.Status, notify.StatusKey = "ok", "overview.on"
		notify.Lines = []string{tr.T("overview.notify_daily", n.Time), tr.T("overview.recipients", len(n.Recipients))}
	} else {
		notify.Status, notify.StatusKey = "off", "overview.off"
	}
	tiles = append(tiles, notify)

	users := module.Tile{Path: usersPath, TitleKey: "nav.users"}
	if list, err := s.Store.Q().ListUsers(r.Context()); err == nil {
		admins := 0
		for _, u := range list {
			if u.IsAdmin() {
				admins++
			}
		}
		users.Lines = []string{tr.T("overview.users", len(list), admins)}
	} else {
		users.Status, users.StatusKey = "warn", "overview.unreadable"
	}
	keep := values.Retention
	preset := tr.T("ttl.permanent")
	if values.Rules.DefaultTTL > 0 {
		preset = formatDuration(tr, values.Rules.DefaultTTL)
	}
	return append(tiles, users,
		module.Tile{Path: settingsPath(TabApprovals), TitleKey: "settings.tab." + TabApprovals,
			Lines: []string{tr.T("overview.approvals", preset, formatDuration(tr, values.Rules.MaxCustomTTL))}},
		module.Tile{Path: settingsPath(TabDisplay), TitleKey: "settings.tab." + TabDisplay,
			Lines: []string{languageName(values.UI.DefaultLanguage), values.UI.Timezone}},
		module.Tile{Path: settingsPath(TabRetention), TitleKey: "settings.tab." + TabRetention,
			Lines: []string{tr.T("overview.retention_logs", keep.LogDays), tr.T("overview.retention_stats", keep.StatsDays)}})
}
