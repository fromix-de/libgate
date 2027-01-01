package system

import (
	"cmp"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/systemdoc"
)

const (
	offsitePage   = "offsite"
	offsiteAction = "offsite/set"
)

// offsiteRequest reads the form. An empty passphrase keeps the stored key.
func offsiteRequest(r *http.Request) (gatectl.Request, string, error) {
	f := func(name string) string { return strings.TrimSpace(r.PostFormValue("offsite_" + name)) }
	var numbers [3]int
	for i, name := range []string{"port", "hour", "keep"} {
		var err error
		if numbers[i], err = strconv.Atoi(f(name)); err != nil {
			return gatectl.Request{}, "", err
		}
	}
	pass := r.PostFormValue("offsite_password")
	if pass != r.PostFormValue("offsite_repeat_password") {
		return gatectl.Request{}, "", errPassphrase
	}
	return gatectl.Request{Op: gatectl.OpSetting, Setting: &gatectl.Setting{Kind: gatectl.SettingOffsite, Offsite: &gatectl.Offsite{
		Enabled: f("enabled") != "", Host: f("host"), Port: numbers[0], User: f("user"), Directory: f("directory"), HostKey: f("host_key"),
		Hour: numbers[1], Keep: numbers[2], Passphrase: pass}}}, "system.setting", nil
}

// offsiteChanges are the forms of the page.
func offsiteChanges() []changeSpec {
	ask := func(op, action string) func(*http.Request) (gatectl.Request, string, error) {
		return func(*http.Request) (gatectl.Request, string, error) { return gatectl.Request{Op: op}, action, nil }
	}
	return []changeSpec{
		{offsiteAction, offsitePage, true, true, offsiteRequest, true},
		{"offsite/test", offsitePage, false, false, ask(gatectl.OpOffsiteTest, "system.offsite_test"), false},
		{"offsite/send", offsitePage, false, true, ask(gatectl.OpOffsiteSend, "system.offsite_send"), false},
	}
}

// offsiteValues are the current values under the names of the form fields.
func offsiteValues(o *gatectl.Offsite) map[string]string {
	return map[string]string{"offsite_enabled": map[bool]string{true: "1"}[o.Enabled], "offsite_host": o.Host, "offsite_port": strconv.Itoa(o.Port), "offsite_user": o.User,
		"offsite_directory": o.Directory, "offsite_host_key": o.HostKey, "offsite_hour": strconv.Itoa(o.Hour), "offsite_keep": strconv.Itoa(o.Keep)}
}

// offsiteServer names the server and the directory.
func offsiteServer(o *gatectl.Offsite) string {
	return strings.TrimSpace(o.User + "@" + net.JoinHostPort(o.Host, strconv.Itoa(o.Port)) + " " + o.Directory)
}

// describeOffsite names the setting for the audit log, without the passphrase.
func describeOffsite(o *gatectl.Offsite) string {
	text := fmt.Sprintf("%s %s, server %s, host key %s, hour %d, keep %d", gatectl.SettingOffsite, map[bool]string{true: "on", false: "off"}[o.Enabled],
		offsiteServer(o), cmp.Or(o.HostKey, "none"), o.Hour, o.Keep)
	if o.Passphrase != "" {
		text += ", new passphrase"
	}
	return text
}

// offsiteState names the state for a badge.
func offsiteState(o *gatectl.Offsite) (status, key string) {
	switch {
	case !o.Enabled:
		return "off", "overview.off"
	case o.Last == nil || o.Last.State == "":
		return "", "system.offsite_waiting"
	case o.Last.State == gatectl.RunRunning:
		return "", "system.offsite_running"
	case o.Last.State == gatectl.RunFailed:
		return "warn", "system.offsite_failed"
	}
	return "ok", "system.offsite_done"
}

// offsiteTile shows the backup on the overview, nil if gatectl does not know
// the setting.
func offsiteTile(o *gatectl.Offsite) *module.Tile {
	if o == nil {
		return nil
	}
	tile := &module.Tile{Path: base + offsitePage, TitleKey: "system.offsite"}
	tile.Status, tile.StatusKey = offsiteState(o)
	if o.Enabled {
		tile.Lines = []string{o.Host}
		if o.Last != nil && !o.Last.Success.IsZero() {
			tile.Lines = append(tile.Lines, o.Last.Success.Format("2006-01-02 15:04"))
		}
	}
	return tile
}

// documentOffsite is the topic of the system documentation.
func documentOffsite(w *systemdoc.Writer, t translate, o *gatectl.Offsite) {
	w.Topic(t("system.offsite"), t("systemdoc.sys.offsite_intro"))
	if !o.Enabled {
		w.Details([][2]string{{t("system.offsite_enabled"), t("systemdoc.no")}})
		return
	}
	keep := t("systemdoc.sys.offsite_all")
	if o.Keep > 0 {
		keep = strconv.Itoa(o.Keep)
	}
	last := t("systemdoc.sys.full_backup_none")
	if o.Last != nil && !o.Last.Success.IsZero() {
		last = w.DateTime(o.Last.Success) + ", " + o.Last.File
	}
	w.Details([][2]string{{t("system.offsite_enabled"), t("systemdoc.yes")}, {t("system.offsite_server"), offsiteServer(o)}, {t("system.offsite_host_key"), o.Fingerprint},
		{t("systemdoc.sys.offsite_encryption"), "X25519 + ML-KEM-768, AES-256-GCM"}, {t("system.offsite_hour"), fmt.Sprintf("%02d:00", o.Hour)}, {t("system.offsite_keep"), keep},
		{t("systemdoc.sys.full_backup_last"), last}})
}

var offsiteTmpl = pageTemplate(`{{template "messages" .}}
{{with .Data.Info}}{{if not .Offsite}}<p class="hint">{{$.L.T "system.offsite_unknown"}}</p>{{end}}{{with .Offsite}}
<section class="card">
<div class="section-head"><h2>{{$.L.T "system.offsite"}} {{with offsiteBadge .}}<span class="badge {{.State}}">{{$.L.T .Key}}</span>{{end}}</h2>
<p class="hint">{{$.L.T "system.offsite_hint"}}</p></div>
{{with .Last}}{{if eq .State "failed"}}<div class="flash error" role="alert">{{$.L.T "system.offsite_last_failed" (.Started.Format "2006-01-02 15:04")}} {{.Error.In $.L.Language}}</div>{{end}}
{{if not .Success.IsZero}}<dl class="facts"><dt>{{$.L.T "system.offsite_last"}}</dt><dd>{{.Success.Format "2006-01-02 15:04"}}, <span class="mono">{{.File}}</span> ({{size .Size}})</dd></dl>{{end}}{{end}}
{{if .Host}}<div class="buttons">
<form method="post" action="/modules/system/offsite/test">{{template "csrf" $}}<button>{{$.L.T "system.offsite_test"}}</button></form>
{{if .HasPassphrase}}<form method="post" action="/modules/system/offsite/send" data-reauth="{{$.L.T "system.offsite_send_question"}}">{{template "csrf" $}}{{$.ReauthFields "password"}}<button>{{$.L.T "system.offsite_send"}}</button></form>{{end}}
</div>{{end}}
</section>
<form method="post" action="/modules/system/offsite/set" class="card" id="offsite" data-draft autocomplete="off">{{template "csrf" $}}
<input type="hidden" name="_draft" value="1"><input type="hidden" name="_title" value="{{$.L.T "system.offsite"}}">
{{range $name, $value := offsiteValues .}}<input type="hidden" name="old_{{$name}}" value="{{$value}}">{{end}}
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr class="group"><th colspan="2" scope="colgroup">{{$.L.T "system.offsite_server"}}</th></tr>
<tr><th scope="row"><label for="offsite_enabled">{{$.L.T "system.offsite_enabled"}}</label></th><td><input type="checkbox" id="offsite_enabled" name="offsite_enabled" value="1" class="switch"{{if .Enabled}} checked{{end}}></td></tr>
<tr><th scope="row"><label for="offsite_host">{{$.L.T "system.offsite_host"}}</label><span class="note">{{$.L.T "system.offsite_host_hint"}}</span></th><td><input type="text" id="offsite_host" name="offsite_host" value="{{.Host}}" class="mono" spellcheck="false" maxlength="253"></td></tr>
<tr><th scope="row"><label for="offsite_user">{{$.L.T "system.offsite_user"}}</label></th><td><input type="text" id="offsite_user" name="offsite_user" value="{{.User}}" class="mono" spellcheck="false" maxlength="64" autocomplete="off"></td></tr>
<tr><th scope="row"><label for="offsite_directory">{{$.L.T "system.offsite_directory"}}</label><span class="note">{{$.L.T "system.offsite_directory_hint"}}</span></th><td><input type="text" id="offsite_directory" name="offsite_directory" value="{{.Directory}}" class="mono" spellcheck="false" maxlength="200"></td></tr>
<tr><th scope="row">{{$.L.T "system.offsite_key"}}<span class="note keep">{{$.L.T "system.offsite_key_hint"}}</span></th><td><code class="mono wrap">{{.PublicKey}}</code> <button type="button" data-copy="{{.PublicKey}}" data-copied="{{$.L.T "setup.copied"}}" hidden>{{$.L.T "setup.copy"}}</button></td></tr>
<tr><th scope="row"><label for="offsite_host_key">{{$.L.T "system.offsite_host_key"}}</label><span class="note keep">{{with .Fingerprint}}<span class="mono">{{.}}</span>{{else}}{{$.L.T "system.offsite_host_key_hint"}}{{end}}</span></th><td><textarea id="offsite_host_key" name="offsite_host_key" rows="3" class="mono" spellcheck="false" maxlength="2000">{{.HostKey}}</textarea></td></tr>
</tbody><tbody>
<tr class="group"><th colspan="2" scope="colgroup">{{$.L.T "system.offsite_encryption"}}<span class="note">{{$.L.T "system.offsite_encryption_hint"}}</span></th></tr>
<tr><th scope="row"><label for="offsite_password">{{$.L.T "system.passphrase"}}</label><span class="note keep">{{if .HasPassphrase}}{{$.L.T "system.offsite_passphrase_kept"}}{{else}}{{$.L.T "system.offsite_passphrase_hint"}}{{end}}</span></th><td><input type="password" id="offsite_password" name="offsite_password" minlength="12" autocomplete="new-password"></td></tr>
<tr><th scope="row"><label for="offsite_repeat_password">{{$.L.T "system.passphrase_again"}}</label></th><td><input type="password" id="offsite_repeat_password" name="offsite_repeat_password" minlength="12" autocomplete="new-password"></td></tr>
</tbody></table>
<details class="advanced">{{$.Advanced}}
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr><th scope="row"><label for="offsite_port">{{$.L.T "system.offsite_port"}}</label></th><td><input type="number" id="offsite_port" name="offsite_port" data-default="22" min="1" max="65535" required value="{{.Port}}" class="num"></td></tr>
<tr><th scope="row"><label for="offsite_hour">{{$.L.T "system.offsite_hour"}}</label><span class="note">{{$.L.T "system.offsite_hour_hint"}}</span></th><td><input type="number" id="offsite_hour" name="offsite_hour" data-default="2" min="0" max="23" required value="{{.Hour}}" class="num"></td></tr>
<tr><th scope="row"><label for="offsite_keep">{{$.L.T "system.offsite_keep"}}</label><span class="note">{{$.L.T "system.offsite_keep_hint"}}</span></th><td><input type="number" id="offsite_keep" name="offsite_keep" data-default="14" min="0" max="3650" required value="{{.Keep}}" class="num"></td></tr>
</tbody></table></details>
{{template "savebar" $}}
</form>
{{end}}{{end}}`)

// offsiteBadge returns the state for the page.
func offsiteBadge(o *gatectl.Offsite) struct{ State, Key string } {
	state, key := offsiteState(o)
	return struct{ State, Key string }{state, key}
}
