package system

import (
	"html/template"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/fromix-de/libgate/cert"
	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/i18n"
	"github.com/fromix-de/libgate/webui"
)

// The templates follow the conventions of the settings pages of the web
// interface (see webui/static/app.js):
//
//   - A form with data-draft is saved in the draft. _title names the entry,
//     _key tells several forms posted to one path apart. The script shows
//     changed fields with their previous value and the number of unsaved
//     changes. A form with data-draft-action is a change in itself, for
//     example the removal of a route.
//   - A form with data-reauth is carried out at once; the script asks for
//     the password in a dialog, without script the field in noscript is
//     shown. The value of data-reauth is the question of the dialog.
//
// The lists of the network page are edit tables (webui.EditTable, net.go).
const partials = `
{{define "csrf"}}<input type="hidden" name="csrf_token" value="{{.CSRF}}">{{end}}
{{define "savebar"}}<div class="save-bar" data-draft-bar><p class="hint" data-draft-status>{{.L.T "settings.draft_hint"}}</p>
<div class="buttons"><button type="button" data-draft-reset hidden>{{.L.T "settings.discard_unsaved"}}</button><button class="primary">{{.L.T "settings.save_draft"}}</button></div></div>{{end}}
{{define "tablesection"}}<section class="card">
<div class="section-head"><h2>{{.Section.Heading}}</h2><p class="hint">{{.Section.Text}}</p>{{with .Section.Badge}}<p><span class="badge {{$.Section.State}}">{{.}}</span></p>{{end}}</div>
{{.Page.EditTable .Section.Table}}
</section>
{{end}}
{{define "messages"}}{{with .Data}}
{{if .ErrorKey}}<div class="flash error" role="alert">{{$.L.T .ErrorKey}}</div>{{end}}
{{if .Error}}<div class="flash error" role="alert">{{.Error}}</div>{{end}}
{{if .MessageKey}}<div class="flash" role="status">{{$.L.T .MessageKey}}</div>{{end}}
{{if .Message}}<div class="flash" role="status">{{.Message}}</div>{{end}}
{{if .Output}}<section class="card"><h2>{{if .OutputKey}}{{$.L.T .OutputKey}}{{end}}</h2><pre class="file">{{.Output}}</pre></section>{{end}}
{{with .Info}}{{range .Errors}}<div class="flash error" role="alert">{{.In $.L.Language}}</div>{{end}}{{end}}
{{end}}{{end}}
`

func pageTemplate(text string) *template.Template {
	return template.Must(template.Must(template.New("page").Funcs(template.FuncMap{"join": strings.Join, "lines": func(s []string) string { return strings.Join(s, "\n") }, "rows": func(s []string) int { return max(3, len(s)+1) }, "byName": byName, "networkTables": networkTables, "snmpValues": snmpValues, "snmpHash": snmpHash, "offsiteValues": offsiteValues, "offsiteBadge": offsiteBadge, "snmpHashes": func() []string { return gatectl.SNMPHashes }, "routingTables": routingTables, "statusTables": statusTables, "uptime": uptime, "clock": clockBadge, "logLink": logBadge, "logReason": logReason, "authorities": cert.Authorities,
		"list": func(v ...string) []string { return v }, "ofKind": ofKind, "updateRows": updateRows, "fetchForm": func(page any, kind string, busy bool) fetchForm { return fetchForm{page, kind, busy} }, "intervals": func() []string { return intervals },
		"size":       fileSize,
		"section":    func(p webui.Page, s tableSection) sectionContext { return sectionContext{p, s} },
		"updateList": func(l i18n.Translator, items []gatectl.UpdateItem) updateList { return updateList{l, items} }}).Parse(partials)).Parse(text))
}

// sectionContext is the data of the template "tablesection".
type sectionContext struct {
	Page    webui.Page
	Section tableSection
}

// fileSize formats a size in KB or, from 10 MB, in MB.
func fileSize(n int64) string {
	if n >= 10<<20 {
		return strconv.FormatInt((n+1<<19)>>20, 10) + " MB"
	}
	return strconv.FormatInt((n+1023)/1024, 10) + " KB"
}

type badge struct{ State, Key string }

// clockBadge is clockState for a template, nil without a statement.
func clockBadge(s *gatectl.SystemInfo) *badge {
	if state, key := clockState(s); key != "" {
		return &badge{state, key}
	}
	return nil
}

// logBadge is logState for a template, nil without a log host.
func logBadge(s *gatectl.SystemInfo) *badge {
	if state, key := logState(s); key != "" {
		return &badge{state, key}
	}
	return nil
}

// byName reports whether a server is configured by name: the packet filter
// then cannot be limited to its address.
func byName(servers []string) bool {
	return slices.ContainsFunc(servers, func(s string) bool {
		_, err := netip.ParseAddr(s)
		return s != "" && err != nil
	})
}

var networkTmpl = pageTemplate(`{{template "messages" .}}
{{with .Data.Info}}
<section class="card">
<div class="section-head"><h2>{{$.L.T "system.identity"}}</h2><p class="hint">{{$.L.T "system.names_hint"}}</p></div>
<form method="post" action="/modules/system/names/hostname" id="names" data-draft>{{template "csrf" $}}
<input type="hidden" name="_draft" value="1"><input type="hidden" name="_title" value="{{$.L.T "system.identity"}}">
<input type="hidden" name="old_hostname" value="{{.Hostname}}"><input type="hidden" name="old_domain" value="{{.Domain}}">
<table class="props"><tbody>
<tr><th scope="row"><label for="hostname">{{$.L.T "system.hostname"}}</label></th><td><input type="text" id="hostname" name="hostname" required value="{{.Hostname}}" class="mono" spellcheck="false" maxlength="63"></td></tr>
<tr><th scope="row"><label for="domain">{{$.L.T "system.domain"}}</label></th><td><input type="text" id="domain" name="domain" required value="{{.Domain}}" class="mono" spellcheck="false" maxlength="190"></td></tr>
</tbody></table>
{{template "savebar" $}}
</form>
</section>
{{end}}

{{with .Data.State}}{{range networkTables $ .}}{{template "tablesection" (section $ .)}}{{end}}{{end}}`)

var routingTmpl = pageTemplate(`{{template "messages" .}}
{{with .Data.State}}{{range routingTables $ .}}{{template "tablesection" (section $ .)}}{{end}}{{end}}`)

var timeTmpl = pageTemplate(`{{template "messages" .}}
{{with .Data.Info}}
<form method="post" action="/modules/system/time/zone" class="card" id="time" data-draft>{{template "csrf" $}}
<input type="hidden" name="_draft" value="1"><input type="hidden" name="_title" value="{{$.L.T "system.time"}}">
<input type="hidden" name="old_zone" value="{{.Zone}}"><input type="hidden" name="old_servers" value="{{join .NTPServers " "}}"><input type="hidden" name="old_ntp_trusted" value="{{if eq .NTPTrust "yes"}}1{{end}}">
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr class="group"><th colspan="2" scope="colgroup">{{$.L.T "system.time"}}<span class="note">{{$.L.T "system.time_hint"}}</span></th></tr>
<tr><th scope="row">{{$.L.T "system.time_now"}}</th><td>{{.Time.Format "2006-01-02 15:04:05 MST"}}<div class="hint mono">{{.NTPStatus}}</div></td></tr>
<tr><th scope="row"><label for="zone">{{$.L.T "system.zone"}}</label></th><td>{{$.ZoneSelect "zone" .Zone false}}</td></tr>
<tr><th scope="row"><label for="servers">{{$.L.T "system.ntp_servers"}}</label><span class="note">{{$.L.T "system.ntp_servers_hint"}}</span></th><td><input type="text" id="servers" name="servers" required value="{{range $i, $s := .NTPServers}}{{if $i}} {{end}}{{$s}}{{end}}" class="mono" spellcheck="false" maxlength="500">{{if byName .NTPServers}}<p class="hint">{{$.L.T "system.by_name"}}</p>{{end}}</td></tr>
</tbody></table>
{{if .NTPTrust}}<details class="advanced">{{$.Advanced}}
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr><th scope="row"><label for="ntp_trusted">{{$.L.T "system.ntp_trusted"}}</label><span class="note">{{$.L.T "system.ntp_trusted_hint"}}</span></th><td><input type="checkbox" id="ntp_trusted" name="ntp_trusted" value="1" class="switch" data-default=""{{if eq .NTPTrust "yes"}} checked{{end}}></td></tr>
</tbody></table></details>{{end}}
{{template "savebar" $}}
</form>
{{end}}`)

var logTmpl = pageTemplate(`{{template "messages" .}}
{{with .Data.Info}}
<form method="post" action="/modules/system/time/syslog" class="card" id="syslog" data-draft>{{template "csrf" $}}
<input type="hidden" name="_draft" value="1"><input type="hidden" name="_title" value="{{$.L.T "system.log_target"}}">
<input type="hidden" name="old_log_host" value="{{.LogHost}}"><input type="hidden" name="old_log_port" value="{{.LogPort}}"><input type="hidden" name="old_log_proto" value="{{.LogProto}}"><input type="hidden" name="old_log_ca" value="{{.LogCA}}">
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr class="group"><th colspan="2" scope="colgroup">{{$.L.T "system.log_target"}}<span class="note">{{$.L.T "system.log_hint"}}</span></th></tr>
{{with logLink .}}{{if eq .State "warn"}}<tr><td colspan="2"><div class="flash error state"><strong>{{$.L.T .Key}}</strong> {{logReason $.Data.Info | $.L.T}}{{with $.Data.Info.LogLink}}{{with .Detail.In $.L.Language}}<small>{{$.L.T "system.log_message" .}}</small>{{end}}{{end}}</div></td></tr>
{{else}}<tr><th scope="row">{{$.L.T "system.log_link"}}</th><td><span class="badge {{.State}}">{{$.L.T .Key}}</span></td></tr>{{end}}{{end}}
<tr><th scope="row"><label for="log_host">{{$.L.T "system.log_host"}}</label><span class="note">{{$.L.T "system.log_host_hint"}}</span></th><td><input type="text" id="log_host" name="log_host" value="{{.LogHost}}" class="mono" spellcheck="false" maxlength="253">{{if byName (list .LogHost)}}<p class="hint">{{$.L.T "system.by_name"}}</p>{{end}}</td></tr>
<tr><th scope="row"><label for="log_port">{{$.L.T "system.log_port"}}</label></th><td><input type="number" id="log_port" name="log_port" min="1" max="65535" value="{{if .LogPort}}{{.LogPort}}{{else}}514{{end}}" class="num"></td></tr>
<tr><th scope="row"><label for="log_proto">{{$.L.T "system.log_proto"}}</label></th><td><select id="log_proto" name="log_proto">{{$p := .LogProto}}
<option value="udp"{{if eq $p "udp"}} selected{{end}}>UDP</option><option value="tcp"{{if eq $p "tcp"}} selected{{end}}>TCP</option><option value="tls"{{if eq $p "tls"}} selected{{end}}>TLS</option></select><p class="hint" data-when="log_proto=udp">{{$.L.T "system.log_udp"}}</p></td></tr>
<tr data-when="log_proto=tls"><th scope="row"><label for="log_ca">{{$.L.T "system.log_ca"}}</label><span class="note">{{$.L.T "system.log_ca_hint"}}</span></th><td><textarea id="log_ca" name="log_ca" rows="5" class="mono" spellcheck="false" maxlength="16384" placeholder="-----BEGIN CERTIFICATE-----">{{.LogCA}}</textarea>
<p><label class="button file-button" hidden data-file-for="log_ca">{{$.L.T "system.log_ca_file"}}<input type="file" accept=".pem,.crt,.cer" class="visually-hidden"></label></p>
{{range authorities .LogCA}}<p class="hint wide">{{$.L.T "system.log_ca_active" .Subject (.NotAfter.Format "2006-01-02")}}{{if $.Data.Info.Time.After .NotAfter}} <span class="badge warn">{{$.L.T "system.log_ca_expired"}}</span>{{end}}<br><span class="mono">SHA-256 {{.Fingerprint}}</span></p>{{end}}</td></tr>
</tbody></table>
{{with $.Data.RequestLog}}<details class="advanced">{{$.Advanced}}
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr><th scope="row"><label for="log_requests">{{$.L.T .LabelKey}}</label><span class="note">{{$.L.T .HintKey}}</span></th><td><input type="checkbox" id="log_requests" name="log_requests" value="1" class="switch" data-default=""{{if call .Forwarded}} checked{{end}}></td></tr>
</tbody></table></details>{{end}}
{{template "savebar" $}}
</form>
{{end}}`)

var accessTmpl = pageTemplate(`{{template "messages" .}}
{{with .Data.State}}{{with .Access}}
{{$error := .Error.In $.L.Language}}
<section class="card">
<form method="post" action="/modules/system/source" data-draft>{{template "csrf" $}}<input type="hidden" name="revision" value="{{.Revision}}">
<input type="hidden" name="_draft" value="1"><input type="hidden" name="_title" value="{{$.L.T "system.acl_mgmt"}}">
<input type="hidden" name="old" value="{{join .Sources ", "}}">
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr class="group"><th colspan="2" scope="colgroup">{{$.L.T "system.acl_mgmt"}}<span class="note">{{$.L.T "system.access_hint" .Interface}}</span></th></tr>
{{if not $error}}<tr><th scope="row"><label for="mgmt-sources">{{$.L.T "system.acl_clients_sources"}}</label><span class="note keep">{{$.L.T "system.acl_mgmt_sources_hint"}}</span></th>
<td><textarea id="mgmt-sources" name="sources" rows="{{rows .Sources}}" required class="mono" spellcheck="false" maxlength="2000">{{lines .Sources}}</textarea></td></tr>{{end}}
</tbody></table>
{{if $error}}<p class="hint" role="alert">{{$error}}</p>
{{else if .Pending}}<p class="hint">{{$.L.T "system.source_locked"}} <a href="/settings/review">{{$.L.T "settings.changes"}}</a></p>
{{else}}{{template "savebar" $}}{{end}}
</form>
</section>
{{if .Clients}}
<section class="card">
<form method="post" action="/modules/system/clients" data-draft>{{template "csrf" $}}<input type="hidden" name="revision" value="{{.Revision}}">
<input type="hidden" name="_draft" value="1"><input type="hidden" name="_title" value="{{$.L.T "system.acl_clients"}}">
<input type="hidden" name="old" value="{{join .Clients ", "}}">
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr class="group"><th colspan="2" scope="colgroup">{{$.L.T "system.acl_clients"}}<span class="note">{{$.L.T "system.acl_clients_hint" .ClientsPort .ClientsAddress}}</span></th></tr>
<tr><th scope="row"><label for="clients-sources">{{$.L.T "system.acl_clients_sources"}}</label><span class="note">{{$.L.T "system.acl_clients_sources_hint"}}</span></th>
<td><textarea id="clients-sources" name="sources" rows="{{rows .Clients}}" required class="mono" spellcheck="false" maxlength="2000">{{lines .Clients}}</textarea></td></tr>
</tbody></table>
{{if or (.Error.In "en") .Pending}}<p class="hint">{{$.L.T "system.acl_clients_locked"}}</p>{{else}}{{template "savebar" $}}{{end}}
</form>
</section>
{{end}}
{{end}}
{{with $.Data.Info}}{{with .SSH}}
<section class="card">
<form method="post" action="/modules/system/access/ssh" id="ssh" data-draft>{{template "csrf" $}}
<input type="hidden" name="_draft" value="1"><input type="hidden" name="_title" value="{{$.L.T "system.ssh"}}">
<input type="hidden" name="old_ssh_key_only" value="{{if .KeyOnly}}1{{end}}">
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr class="group"><th colspan="2" scope="colgroup">{{$.L.T "system.ssh"}}<span class="note">{{$.L.T "system.ssh_hint"}} <a href="/modules/system/accounts">{{$.L.T "system.accounts"}}</a></span></th></tr>
<tr><th scope="row"><label for="ssh_key_only">{{$.L.T "system.ssh_key_only"}}</label><span class="note">{{$.L.T "system.ssh_key_only_hint"}}</span></th><td><input type="checkbox" id="ssh_key_only" name="ssh_key_only" value="1" class="switch" data-default=""{{if .KeyOnly}} checked{{end}}></td></tr>
</tbody></table>
{{template "savebar" $}}
</form>
</section>
{{end}}{{end}}
{{with .Outbound}}{{$error := .Error.In $.L.Language}}{{if or .Services $error}}
<section class="card">
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr class="group"><th colspan="2" scope="colgroup">{{$.L.T "system.outbound"}}<span class="note">{{$.L.T "system.outbound_hint"}}</span></th></tr>
{{range .Services}}<tr><th scope="row">{{$.L.T (print "system.outbound." .Name)}}</th><td>{{if .Any}}{{$.L.T "system.outbound_any"}}{{else if .Hosts}}<span class="mono">{{join .Hosts ", "}}</span>{{else}}{{$.L.T "system.outbound_none"}}{{end}}{{if and .Ports (or .Any .Hosts)}}<div class="hint">{{$.L.T "system.outbound_ports" .Ports}}</div>{{end}}</td></tr>
{{end}}</tbody></table>
{{with $error}}<p class="hint">{{.}}</p>{{end}}
</section>
{{end}}{{end}}
{{end}}`)

var statusTmpl = pageTemplate(`{{template "messages" .}}
{{with .Data.Info}}
<section class="card">
<div class="section-head"><h2>{{$.L.T "system.state"}}</h2></div>
<dl class="facts">
<dt>{{$.L.T "system.hostname"}}</dt><dd class="mono">{{.Hostname}}{{if .Domain}}.{{.Domain}}{{end}}</dd>
<dt>{{$.L.T "system.version"}}</dt><dd>{{.Version}}</dd>
<dt>{{$.L.T "system.time_now"}}</dt><dd>{{.Time.Format "2006-01-02 15:04:05 MST"}}{{with clock .}} <span class="badge {{.State}}" title="{{$.Data.Info.NTPStatus}}">{{$.L.T .Key}}</span>{{end}}</dd>
{{with uptime .}}<dt>{{$.L.T "system.uptime"}}</dt><dd>{{.}} <span class="hint">({{$.L.T "system.booted" ($.Data.Info.Booted.Format "2006-01-02 15:04")}})</span></dd>{{end}}
<dt>{{$.L.T "system.load"}}</dt><dd>{{.Load}} <span class="hint">({{$.L.T "system.load_text"}})</span></dd>
</dl>
</section>
{{range statusTables $ .}}{{template "tablesection" (section $ .)}}{{end}}
<section class="card">
<div class="section-head"><h2>{{$.L.T "system.power"}}</h2><p class="hint">{{$.L.T "system.power_hint"}}</p></div>
<div class="buttons">
<form method="post" action="/modules/system/services/power" data-reauth="{{$.L.T "system.reboot_confirm"}}">{{template "csrf" $}}<input type="hidden" name="action" value="reboot">{{$.ReauthFields "password"}}<button class="danger">{{$.L.T "system.reboot"}}</button></form>
<form method="post" action="/modules/system/services/power" data-reauth="{{$.L.T "system.halt_confirm"}}">{{template "csrf" $}}<input type="hidden" name="action" value="halt">{{$.ReauthFields "password"}}<button class="danger">{{$.L.T "system.halt"}}</button></form>
</div>
</section>
{{end}}`)

var maintenanceTmpl = pageTemplate(`{{template "messages" .}}
{{with .Data.Info}}
<section class="card">
<div class="section-head"><h2>{{$.L.T "system.backup"}}</h2>
<p class="hint">{{$.L.T "system.backup_hint"}}</p></div>
{{with .Backup}}
{{if eq .State "running"}}<p role="status">{{$.L.T "system.backup_running"}} {{.Started.Format "15:04:05"}}</p>{{end}}
{{if eq .State "failed"}}<div class="flash error" role="alert">{{$.L.T "system.backup_failed"}} {{.Error.In $.L.Language}}</div>{{end}}
{{if eq .State "done"}}<p>{{if $.User.IsAdmin}}<a href="/modules/system/backup/download?file={{.File}}" class="mono">{{.File}}</a>{{else}}<span class="mono">{{.File}}</span>{{end}} ({{size .Size}}, {{.Finished.Format "2006-01-02 15:04"}})</p>
<form class="inline" method="post" action="/modules/system/maintenance/backup-delete" data-reauth="{{$.L.T "system.backup_delete_question"}}">{{template "csrf" $}}<input type="hidden" name="file" value="{{.File}}">{{$.ReauthFields "password"}}<button class="danger">{{$.L.T "action.delete"}}</button></form>{{end}}
{{end}}
{{if $.User.IsAdmin}}<form method="post" action="/modules/system/maintenance/backup" data-reauth="{{$.L.T "system.backup_question"}}">{{template "csrf" $}}
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr><th scope="row"><label for="passphrase">{{$.L.T "system.passphrase"}}</label><span class="note keep">{{$.L.T "system.passphrase_hint"}}</span></th><td><input type="password" id="passphrase" name="passphrase" required minlength="12" autocomplete="new-password"></td></tr>
<tr><th scope="row"><label for="passphrase_again">{{$.L.T "system.passphrase_again"}}</label></th><td><input type="password" id="passphrase_again" name="passphrase_again" required minlength="12" autocomplete="new-password"></td></tr>
</tbody></table>
{{$.ReauthFields "password"}}<div class="save-bar"><p class="hint">{{$.L.T "system.backup_restore_hint"}}</p><button class="primary">{{$.L.T "system.backup_create"}}</button></div></form>{{else}}<p class="hint">{{$.L.T "backup.admin_only"}}</p>{{end}}
</section>

<section class="card">
<div class="section-head"><h2>{{$.L.T "system.diagnose"}}</h2></div>
<form method="post" action="/modules/system/maintenance/diagnose">{{template "csrf" $}}
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr><th scope="row"><label for="tool">{{$.L.T "system.tool"}}</label></th><td><select id="tool" name="tool"><option value="ping">ping</option><option value="traceroute">traceroute</option><option value="lookup">{{$.L.T "system.lookup"}}</option></select></td></tr>
<tr><th scope="row"><label for="target">{{$.L.T "system.target"}}</label></th><td><input type="text" id="target" name="target" required class="mono" spellcheck="false" maxlength="253"></td></tr>
{{if and $.Data.State ($.Data.State.HasRdomain 1)}}<tr><th scope="row"><label for="rdomain">{{$.L.T "system.rdomain"}}</label></th><td><select id="rdomain" name="rdomain"><option value="1">1 · {{$.L.T "system.rdomain_services"}}</option><option value="0">0 · {{$.L.T "system.rdomain_mgmt"}}</option></select></td></tr>{{end}}
</tbody></table>{{if not (and $.Data.State ($.Data.State.HasRdomain 1))}}<input type="hidden" name="rdomain" value="0">{{end}}
<div class="save-bar"><span></span><button>{{$.L.T "system.run"}}</button></div></form>
</section>
{{end}}`)

// accountsTmpl lists the web users with their system access and SSH keys.
var accountsTmpl = pageTemplate(`{{with .Data}}
{{if .ErrorKey}}<div class="flash error" role="alert">{{$.L.T .ErrorKey}}</div>{{end}}
{{if .Error}}<div class="flash error" role="alert">{{.Error}}</div>{{end}}
{{if .Message}}<div class="flash" role="status">{{.Message}}</div>{{end}}
<section class="card">
<div class="section-head"><h2>{{$.L.T "system.accounts"}}</h2><a class="button" href="/users#new-user">{{$.L.T "system.account_new"}}</a>
<p class="hint">{{$.L.T "system.accounts_hint"}}</p></div>
<div class="table-wrap"><table>
<thead><tr><th scope="col">{{$.L.T "user.username"}}</th><th scope="col">{{$.L.T "user.role"}}</th><th scope="col">{{$.L.T "system.account"}}</th><th scope="col">{{$.L.T "system.keys"}}</th></tr></thead>
<tbody>{{range .Rows}}{{$row := .}}
<tr><td class="mono">{{.User.Username}}</td><td>{{$.RoleNames .User.Roles}}</td>
<td>{{if .User.IsAdmin}}
{{if .Access}}<p>{{if .Present}}<span class="badge ok">{{$.L.T "system.account_active"}}</span>{{else}}<span class="badge warn">{{$.L.T "system.account_missing"}}</span>{{end}}</p>
{{if not .Present}}<form class="inline" method="post" action="/modules/system/accounts/grant" data-reauth="{{$.L.T "system.account_rewrite_question" .User.Username}}">{{template "csrf" $}}<input type="hidden" name="user_id" value="{{.User.ID}}">{{$.ReauthFields "password"}}<button>{{$.L.T "system.account_rewrite"}}</button></form>{{end}}
<form class="inline" method="post" action="/modules/system/accounts/revoke" data-reauth="{{$.L.T "system.account_revoke_confirm"}}">{{template "csrf" $}}<input type="hidden" name="user_id" value="{{.User.ID}}">{{$.ReauthFields "password"}}<button class="danger">{{$.L.T "system.account_revoke"}}</button></form>
{{else}}<form class="inline" method="post" action="/modules/system/accounts/grant" data-reauth="{{if .Existing}}{{$.L.T "system.account_takeover_question" .User.Username}}{{else}}{{$.L.T "system.account_grant_question" .User.Username}}{{end}}">{{template "csrf" $}}<input type="hidden" name="user_id" value="{{.User.ID}}">{{$.ReauthFields "password"}}<button>{{$.L.T "system.account_grant"}}</button></form>{{end}}
{{else}}<span class="hint">{{$.L.T "system.account_admins_only"}}</span>{{end}}</td>
<td>{{range .Keys}}
<form class="inline key" method="post" action="/modules/system/accounts/key-delete" data-reauth="{{$.L.T "system.key_delete_question"}}">{{template "csrf" $}}<input type="hidden" name="user_id" value="{{$row.User.ID}}"><input type="hidden" name="key_id" value="{{.ID}}">
<span class="mono" title="{{.PublicKey}}">{{printf "%.40s" .PublicKey}}…</span>{{if not $row.Access}} <span class="badge">{{$.L.T "system.key_inactive"}}</span>{{else if not .OnSystem}} <span class="badge warn">{{$.L.T "system.key_not_on_system"}}</span>{{end}} {{$.ReauthFields "password"}}<button class="link">{{$.L.T "action.delete"}}</button></form>
{{end}}
{{if .SystemKeys}}
<form class="inline key" method="post" action="/modules/system/accounts/key-add" data-reauth="{{$.L.T "system.key_adopt_question" $row.User.Username}}">{{template "csrf" $}}<input type="hidden" name="user_id" value="{{$row.User.ID}}">
{{range .SystemKeys}}<input type="hidden" name="key" value="{{.}}"><span class="mono" title="{{.}}">{{printf "%.40s" .}}…</span> {{end}}<span class="badge warn">{{$.L.T "system.key_system_only"}}</span> {{$.ReauthFields "password"}}<button class="link">{{$.L.T "system.key_adopt"}}</button></form>
<p class="hint warn-text">{{$.L.T "system.key_system_only_hint"}}</p>
{{end}}
{{if and .User.IsAdmin .Access}}<details class="row-edit key-fold"><summary><span></span> <span class="button small">{{$.L.T "system.key_new"}}</span></summary><form class="inline key-add" method="post" action="/modules/system/accounts/key-add" data-reauth="{{$.L.T "system.key_add_question" .User.Username}}">{{template "csrf" $}}<input type="hidden" name="user_id" value="{{.User.ID}}">
<textarea name="key" rows="1" required placeholder="ssh-ed25519 AAAA…" aria-label="{{$.L.T "system.key_new"}} {{.User.Username}}" class="mono" spellcheck="false"></textarea>
<label class="button file-button" hidden data-file-for="key" data-file-append>{{$.L.T "system.key_file"}}<input type="file" accept=".pub,text/plain" class="visually-hidden"></label>{{$.ReauthFields "password"}}<button>{{$.L.T "action.add"}}</button></form></details>
{{else if .User.IsAdmin}}<p class="hint">{{$.L.T "system.key_needs_account"}}</p>{{end}}
</td></tr>
{{end}}</tbody></table></div>
</section>
{{if .Unlinked}}
<section class="card">
<div class="section-head"><h2>{{$.L.T "system.unlinked"}}</h2>
<p class="hint">{{$.L.T "system.unlinked_hint"}}</p></div>
<p>{{range .Unlinked}}<span class="mono">{{.}}</span> {{end}}</p>
</section>
{{end}}
{{if .Orphans}}
<section class="card">
<div class="section-head"><h2>{{$.L.T "system.orphans"}}</h2><p class="hint">{{$.L.T "system.orphans_hint"}}</p></div>
{{range .Orphans}}
<form class="inline" method="post" action="/modules/system/accounts/remove" data-reauth="{{$.L.T "system.account_revoke_confirm"}}">{{template "csrf" $}}<input type="hidden" name="name" value="{{.}}">
<span class="mono">{{.}}</span> {{$.ReauthFields "password"}}<button class="danger">{{$.L.T "system.account_remove"}}</button></form>
{{end}}
</section>
{{end}}
{{end}}`)
