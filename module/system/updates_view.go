package system

// updatesTmpl is the page of updates: a running or failed search or
// download, the running or last installation, the checked plan with its
// verified texts, what the last search found, the restore of the product,
// the upload and the settings of the sources.
var updatesTmpl = pageTemplate(`{{define "updateitems"}}
<table class="list updates"><thead><tr><th scope="col">{{.L.T "system.update_name"}}</th><th scope="col">{{.L.T "system.update_change"}}</th><th scope="col">{{.L.T "system.update_effect"}}</th></tr></thead><tbody>
{{range .Items}}<tr><td><span class="mono">{{.Name}}</span>{{if .Class}} <span class="badge{{if eq .Class "security"}} warn{{end}}">{{$.L.T (printf "system.update_class_%s" .Class)}}</span>{{end}}</td>
<td>{{if .From}}<span class="mono">{{.From}} → {{.To}}</span>{{if .Summary}}<br>{{.Summary}}{{end}}{{else if eq .Kind "packages"}}{{$.L.T "system.update_new"}} <span class="mono">{{.To}}</span>{{else}}{{.Summary}}{{end}}
{{if or .Date .Size}}<br><span class="note">{{if .Date}}{{.Date}}{{end}}{{if and .Date .Size}}, {{end}}{{if .Size}}{{size .Size}}{{end}}</span>{{end}}
{{if .Notes}}<details><summary>{{$.L.T "system.update_description"}}</summary><pre class="file notes">{{.Notes}}</pre></details>{{end}}
{{if .NotesURL}}<a href="{{.NotesURL}}" rel="noopener noreferrer" target="_blank">{{$.L.T "system.update_errata_link"}}</a>{{end}}
{{if .Homepage}}<a href="{{.Homepage}}" rel="noopener noreferrer" target="_blank">{{$.L.T "system.update_homepage"}}</a>{{end}}</td>
<td>{{if .Kernel}}{{$.L.T "system.update_needs_reboot"}}{{else if .Service}}{{$.L.T "system.update_restarts" .Service}}{{else if or .From (eq .Kind "packages")}}{{$.L.T "system.update_no_interruption"}}{{else if .Summary}}{{$.L.T "system.update_on_restart"}}{{else}}{{$.L.T "system.update_effect_unknown"}}{{end}}</td></tr>
{{end}}</tbody></table>
{{if .Classified}}<p class="hint">{{.L.T "system.update_class_source"}}</p>{{end}}
{{end}}{{define "fetchform"}}<form method="post" action="/modules/system/updates/fetch">{{template "csrf" .Page}}<input type="hidden" name="kind" value="{{.Kind}}"><button{{if .Busy}} disabled{{end}}>{{.Page.L.T "system.update_fetch_button"}}</button></form>{{end}}{{template "messages" .}}
{{with .Data}}{{$u := .Update}}
{{with $u}}{{with .Job}}
<section class="card update-run{{if eq .State "failed"}} failed{{end}}"{{if eq .State "running"}} role="status"{{else}} role="alert"{{end}}>
<h2>{{if eq .Kind "search"}}{{$.L.T "system.update_search"}}{{else}}{{$.L.T "system.update_fetch"}}{{end}}</h2>
{{if eq .State "running"}}<p>{{with .Step.In $.L.Language}}{{.}}{{else}}{{$.L.T "system.update_starting"}}{{end}}</p>
<p class="hint">{{$.L.T "system.update_job_hint"}}</p><span data-poll="/modules/system/updates/state" data-poll-value="{{$.Data.Fingerprint}}" data-poll-seconds="2" hidden></span>{{end}}
{{with .Error.In $.L.Language}}<div class="flash error">{{.}}</div>{{end}}
</section>
{{end}}{{with .Run}}
<section class="card update-run{{if eq .State "failed"}} failed{{end}}"{{if eq .State "running"}} role="status"{{else if eq .State "failed"}} role="alert"{{end}}>
<h2>{{if eq .State "running"}}{{$.L.T "system.update_running"}}{{else if eq .State "done"}}{{$.L.T "system.update_done"}}{{else}}{{$.L.T "system.update_failed"}}{{end}}</h2>
<p><strong>{{.Summary.In $.L.Language}}</strong></p>
{{if eq .State "running"}}<p>{{with .Step.In $.L.Language}}{{.}}{{else}}{{$.L.T "system.update_starting"}}{{end}}</p>
<p class="hint">{{$.L.T "system.update_running_hint"}}</p><span data-poll="/modules/system/updates/state" data-poll-value="{{$.Data.Fingerprint}}" hidden></span>{{end}}
{{with .Error.In $.L.Language}}<div class="flash error">{{.}}</div>{{end}}
{{if .Restored}}<p>{{$.L.T "system.update_restored"}}</p>{{end}}
{{if .Reboot}}<div class="flash warn">{{$.L.T "system.update_reboot"}}</div>
<form method="post" action="/modules/system/services/power" data-reauth="{{$.L.T "system.reboot_confirm"}}">{{template "csrf" $}}<input type="hidden" name="action" value="reboot">{{$.ReauthFields "password"}}<button class="danger">{{$.L.T "system.reboot"}}</button></form>
{{else if .Rebooted}}{{if eq .Kind "system"}}<p>{{$.L.T "system.update_rebooted"}}</p>{{end}}
{{else if and (eq .State "done") (eq .Kind "system")}}<p class="hint">{{$.L.T "system.update_restart_hint"}} <a href="/modules/system/maintenance">{{$.L.T "system.maintenance"}}</a></p>{{end}}
{{if ne .State "running"}}<p class="hint">{{.Started.Local.Format "2006-01-02 15:04"}} – {{.Finished.Local.Format "15:04"}}</p>{{end}}
{{if .Log}}<details{{if ne .State "done"}} open{{end}}><summary>{{$.L.T "system.update_log"}}</summary><pre class="file">{{.Log}}</pre></details>{{end}}
</section>
{{end}}{{end}}

{{with $u}}{{with .Plan}}
<section class="card update-plan">
<h2>{{$.L.T (printf "system.update_kind_%s" .Kind)}}</h2>
{{if eq .Kind "product"}}
<p class="update-versions"><span class="mono">{{.Product}} {{.From}}</span> → <strong class="mono">{{.To}}</strong></p>
{{if .Notes}}<h3>{{$.L.T "system.update_notes"}}</h3><pre class="file notes">{{.Notes}}</pre>{{end}}
{{else if .Items}}
{{template "updateitems" (updateList $.L .Items)}}
{{if eq .Kind "packages"}}<p class="hint">{{$.L.T "system.update_packages_notes"}}</p>{{end}}
{{else}}<p>{{$.L.T "system.update_nothing"}}</p>{{end}}
{{range .Warnings}}<p class="hint">{{.In $.L.Language}}</p>{{end}}
{{if .Key}}<p class="hint">{{$.L.T "system.update_verified" .Key}}</p>{{end}}
{{if or .Items .To}}
<p class="hint">{{$.L.T (printf "system.update_effect_%s" .Kind)}} {{$.L.T "system.update_backup_hint"}} <a href="/modules/system/maintenance">{{$.L.T "system.maintenance"}}</a></p>
<div class="buttons">
<form method="post" action="/modules/system/updates/install" data-reauth="{{$.L.T "system.update_install_question"}}">{{template "csrf" $}}{{$.ReauthFields "password"}}<button class="primary"{{if or (and $u.Run (eq $u.Run.State "running")) (and $u.Job (eq $u.Job.State "running"))}} disabled{{end}}>{{$.L.T "system.update_install"}}</button></form>
<form method="post" action="/modules/system/updates/discard">{{template "csrf" $}}<button>{{$.L.T "system.update_discard"}}</button></form>
</div>
{{end}}
</section>
{{end}}{{end}}

{{$busy := false}}{{with $u}}{{with .Run}}{{if eq .State "running"}}{{$busy = true}}{{end}}{{end}}{{with .Job}}{{if eq .State "running"}}{{$busy = true}}{{end}}{{end}}{{end}}
<section class="card">
<div class="section-head"><h2>{{$.L.T "system.update_online_title"}}</h2>{{if .Source.Online}}<p class="hint">{{$.L.T "system.update_online_hint"}}</p>{{end}}</div>
{{if .Source.Online}}
<table class="list"><thead><tr><th scope="col">{{$.L.T "system.update_area"}}</th><th scope="col">{{$.L.T "system.update_installed"}}</th><th scope="col">{{$.L.T "system.update_status"}}</th></tr></thead><tbody>
{{range updateRows .Latest}}<tr><td>{{if eq .Kind "product"}}{{$.Product.Name}}{{else}}{{$.L.T (printf "system.update_area_%s" .Kind)}}{{end}}</td>
<td>{{with .Installed.In $.L.Language}}{{.}}{{else}}–{{end}}</td>
<td><span class="badge{{with .State}} {{.}}{{end}}">{{if .Arg}}{{$.L.T .Key .Arg}}{{else}}{{$.L.T .Key}}{{end}}</span>{{with .Detail.In $.L.Language}}<br><span class="note">{{.}}</span>{{end}}</td></tr>
{{end}}</tbody></table>
{{with .Latest}}<p class="hint">{{$.L.T "system.update_latest" (.Checked.Local.Format "2006-01-02 15:04")}}</p>
{{if .Newer}}<h3>{{$.L.T "system.update_found_product"}}</h3>
<p class="update-versions"><span class="mono">{{.Product}} {{.Installed}}</span> → <strong class="mono">{{.Version}}</strong></p>
<p class="hint">{{$.L.T "system.update_found_product_hint"}}</p>{{template "fetchform" (fetchForm $ "product" $busy)}}{{end}}
{{range $kind := (list "system" "packages")}}{{with ofKind $.Data.Latest $kind}}<h3>{{$.L.T (printf "system.update_found_%s" $kind)}}</h3>
{{template "updateitems" (updateList $.L .)}}
<p class="hint">{{$.L.T (printf "system.update_found_%s_hint" $kind)}}</p>{{template "fetchform" (fetchForm $ $kind $busy)}}{{end}}{{end}}
{{end}}
<form method="post" action="/modules/system/updates/search">{{template "csrf" $}}<div class="save-bar"><span></span><button class="primary"{{if $busy}} disabled{{end}}>{{$.L.T "system.update_search"}}</button></div></form>
{{else}}<p class="hint">{{$.L.T "system.update_online_off"}}</p>{{end}}
</section>

<section class="card">
<div class="section-head"><h2>{{$.L.T "system.sbom"}}</h2><p class="hint">{{$.L.T "system.sbom_hint"}}</p></div>
<p><a class="button" href="/modules/system/updates/sbom">{{$.L.T "system.sbom_download"}}</a></p>
</section>

{{with $u}}{{with .Restore}}
<section class="card">
<div class="section-head"><h2>{{$.L.T "system.update_restore_title"}}</h2></div>
<p>{{$.L.T "system.update_restore_text" .Product .Version (.Saved.Local.Format "2006-01-02 15:04")}}</p>
<form method="post" action="/modules/system/updates/restore" data-reauth="{{$.L.T "system.update_restore_question"}}">{{template "csrf" $}}{{$.ReauthFields "password"}}
<div class="save-bar"><p class="hint">{{if eq .Product "gateos"}}{{$.L.T "system.update_restore_hint_system"}}{{else}}{{$.L.T "system.update_restore_hint"}}{{end}}</p><button class="danger">{{$.L.T "system.update_restore"}}</button></div></form>
</section>
{{end}}{{end}}

<details class="advanced"{{if not .Source.Online}} open{{end}}>{{$.Advanced}}
<section class="card">
<div class="section-head"><h2>{{$.L.T "system.update_upload_title"}}</h2>
<p class="hint">{{$.L.T "system.update_upload_hint"}}</p></div>
<ul class="hint update-sources">
<li>{{$.L.T "system.update_upload_product" .Product}}</li>
<li>{{$.L.T "system.update_upload_system"}}</li>
<li>{{$.L.T "system.update_upload_packages"}}</li>
</ul>
<form method="post" action="/modules/system/updates/check" data-update-upload="/modules/system/updates/upload" data-upload-failed="{{$.L.T "system.update_upload_failed"}}" data-upload-sending="{{$.L.T "system.update_upload_sending"}}">{{template "csrf" $}}<input type="hidden" name="source" value="upload">
<p><input type="file" id="update-files" multiple required aria-label="{{$.L.T "system.update_files"}}"></p>
<p><progress max="100" value="0" hidden data-upload-progress></progress> <span class="hint" data-upload-status aria-live="polite"></span></p>
<noscript><p class="flash warn">{{$.L.T "system.update_upload_noscript"}}</p></noscript>
<div class="save-bar"><span></span><button class="primary"{{if $busy}} disabled{{end}}>{{$.L.T "system.update_upload_check"}}</button></div>
</form>
</section>

<section class="card">
<div class="section-head"><h2>{{$.L.T "system.update_sources"}}</h2><p class="hint">{{$.L.T "system.update_sources_hint"}}</p></div>
<form method="post" action="/modules/system/updates/source" data-draft>{{template "csrf" $}}
<input type="hidden" name="_draft" value="1"><input type="hidden" name="_title" value="{{$.L.T "system.update_source_title"}}">
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr><th scope="row"><label for="update-online">{{$.L.T "system.update_online_switch"}}</label><span class="note">{{$.L.T "system.update_online_switch_hint"}}</span></th>
<td><input type="checkbox" id="update-online" name="online" value="1" class="switch" data-default="{{if .Default.Online}}1{{end}}"{{if .Source.Online}} checked{{end}}></td></tr>
<tr><th scope="row"><label for="update-interval">{{$.L.T "system.update_interval"}}</label><span class="note">{{$.L.T "system.update_interval_hint"}}</span></th>
<td><select id="update-interval" name="interval" data-default="{{.Default.Interval}}">{{range intervals}}<option value="{{.}}"{{if eq . $.Data.Source.Interval}} selected{{end}}>{{$.L.T (printf "system.update_interval_%s" .)}}</option>{{end}}</select></td></tr>
<tr><th scope="row"><label for="update-url">{{$.L.T "system.update_url"}}</label><span class="note">{{$.L.T "system.update_url_hint"}}</span></th>
<td><input type="url" id="update-url" name="url" data-default="{{.Default.URL}}" value="{{.Source.URL}}" class="mono" spellcheck="false" maxlength="512" required></td></tr>
</tbody></table>
{{template "savebar" $}}
</form>

<form method="post" action="/modules/system/updates/way" data-draft>{{template "csrf" $}}
<input type="hidden" name="_draft" value="1"><input type="hidden" name="_title" value="{{$.L.T "system.update_mirror_title"}}">
{{with $u}}<input type="hidden" name="old_mirror" value="{{.Mirror}}">{{with .Proxy}}<input type="hidden" name="old_proxy_host" value="{{.Host}}"><input type="hidden" name="old_proxy_port" value="{{.Port}}"><input type="hidden" name="old_proxy_user" value="{{.User}}">{{end}}{{end}}
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr><th scope="row"><label for="update-mirror">{{$.L.T "system.update_mirror"}}</label><span class="note">{{$.L.T "system.update_mirror_hint"}}</span></th>
<td><input type="url" id="update-mirror" name="mirror" data-default="{{$.Data.Mirror}}" value="{{with $u}}{{.Mirror}}{{end}}" class="mono" spellcheck="false" maxlength="256" required></td></tr>
{{with $u}}{{with .Proxy}}<tr><th scope="row"><label for="update-proxy">{{$.L.T "system.update_proxy"}}</label><span class="note">{{$.L.T "system.update_proxy_hint"}}</span></th>
<td><span class="field"><input type="text" id="update-proxy" name="proxy_host" data-default="" value="{{.Host}}" maxlength="253" placeholder="proxy.example.org" class="mono" spellcheck="false" autocomplete="off">
<span aria-hidden="true">:</span> <input type="number" name="proxy_port" data-default="" value="{{if .Port}}{{.Port}}{{end}}" min="1" max="65535" step="1" inputmode="numeric" placeholder="3128" class="num port" aria-label="{{$.L.T "settings.port"}}"></span>
{{if and $.Data.ParentHost (ne .Host $.Data.ParentHost)}}<p class="hint">{{$.L.T "system.update_proxy_parent" $.Data.ParentHost $.Data.ParentPort}} <button type="button" class="link" hidden data-fill-proxy_host="{{$.Data.ParentHost}}" data-fill-proxy_port="{{$.Data.ParentPort}}">{{$.L.T "system.update_proxy_take"}}</button></p>{{end}}</td></tr>
<tr><th scope="row"><label for="update-proxy-user">{{$.L.T "system.update_proxy_user"}}</label><span class="note">{{$.L.T "system.update_proxy_user_hint"}}</span></th>
<td><input type="text" id="update-proxy-user" name="proxy_user" data-default="" value="{{.User}}" maxlength="128" spellcheck="false" autocomplete="off"></td></tr>
<tr><th scope="row"><label for="update-proxy-password">{{$.L.T "system.update_proxy_password"}}</label>{{if .HasPassword}}<span class="note keep">{{$.L.T "system.update_proxy_password_kept"}}</span>{{end}}</th>
<td><input type="password" id="update-proxy-password" name="proxy_password" data-default="" maxlength="128" autocomplete="new-password"></td></tr>{{end}}{{end}}
</tbody></table>
{{template "savebar" $}}
</form>

<form method="post" action="/modules/system/updates/test">{{template "csrf" $}}<div class="save-bar"><p class="hint">{{$.L.T "system.update_test_hint"}}</p><button{{if $busy}} disabled{{end}}>{{$.L.T "system.update_test"}}</button></div></form>
</section>
</details>
{{end}}`)
