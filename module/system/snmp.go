package system

import (
	"archive/zip"
	"bytes"
	"cmp"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/module"
	"github.com/fromix-de/libgate/systemdoc"
)

const (
	snmpPage   = "snmp"
	snmpAction = "snmp/set"
	mibsPath   = "snmp/mibs"
	mibsName   = "openbsd-snmp-mibs.zip"
)

// snmpRequest reads the form. An empty password or community keeps the
// stored one.
func snmpRequest(r *http.Request) (gatectl.Request, string, error) {
	f := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	port, err := strconv.Atoi(f("snmp_port"))
	if err != nil {
		return gatectl.Request{}, "", err
	}
	return gatectl.Request{Op: gatectl.OpSetting, Setting: &gatectl.Setting{Kind: gatectl.SettingSNMP, SNMP: &gatectl.SNMP{
		Enabled: f("snmp_enabled") != "", Sources: strings.Fields(strings.ReplaceAll(f("snmp_sources"), ",", " ")), Port: port,
		User: f("snmp_user"), Hash: f("snmp_hash"), AuthPassword: r.PostFormValue("snmp_auth_password"), EncPassword: r.PostFormValue("snmp_enc_password"),
		V2c: f("snmp_v2c") != "", Community: r.PostFormValue("community_password"),
		Contact: f("snmp_contact"), Location: f("snmp_location"), ARP: f("snmp_arp") != ""}}}, "system.setting", nil
}

// snmpValues are the current values under the names of the form fields.
func snmpValues(s *gatectl.SNMP) map[string]string {
	on := func(v bool) string { return map[bool]string{true: "1"}[v] }
	return map[string]string{"snmp_enabled": on(s.Enabled), "snmp_sources": strings.Join(s.Sources, " "), "snmp_port": strconv.Itoa(s.Port),
		"snmp_user": s.User, "snmp_hash": s.Hash, "snmp_v2c": on(s.V2c), "snmp_contact": s.Contact, "snmp_location": s.Location, "snmp_arp": on(s.ARP)}
}

// describeSNMP names the setting for the audit log, without the secrets.
// What is switched off is named as such.
func describeSNMP(s *gatectl.SNMP) string {
	onOff := func(v bool) string { return map[bool]string{true: "on", false: "off"}[v] }
	out := []string{onOff(s.Enabled), "sources " + cmp.Or(strings.Join(s.Sources, " "), "none"), "port " + strconv.Itoa(s.Port),
		"user " + cmp.Or(s.User, "none"), "hash " + s.Hash, "v2c " + onOff(s.V2c), "arp " + onOff(s.ARP)}
	if s.Contact != "" {
		out = append(out, "contact "+s.Contact)
	}
	if s.Location != "" {
		out = append(out, "location "+s.Location)
	}
	for _, secret := range []struct{ name, value string }{{"login password", s.AuthPassword}, {"encryption password", s.EncPassword}, {"community", s.Community}} {
		if secret.value != "" {
			out = append(out, "new "+secret.name)
		}
	}
	return gatectl.SettingSNMP + " " + strings.Join(out, ", ")
}

// snmpTile shows the monitoring on the overview, nil if gatectl does not know
// the setting.
func snmpTile(s *gatectl.SNMP) *module.Tile {
	if s == nil {
		return nil
	}
	tile := &module.Tile{Path: base + snmpPage, TitleKey: "system.snmp", Status: "off", StatusKey: "overview.off"}
	if s.Enabled {
		tile.Status, tile.StatusKey = "ok", "overview.on"
	}
	switch {
	case s.Foreign:
		tile.Lines = []string{"/etc/snmpd.conf"}
	case s.Enabled:
		var versions []string
		if s.User != "" {
			versions = append(versions, "SNMPv3")
		}
		if s.V2c {
			versions = append(versions, "SNMPv2c")
		}
		tile.Lines = []string{strings.Join(versions, ", "), strings.Join(s.Sources, ", ")}
	}
	return tile
}

// mibs sends the descriptions of the values snmpd(8) offers, as they belong
// to the installed version of OpenBSD.
func (p *page) mibs(w http.ResponseWriter, r *http.Request) {
	data, err := mibArchive(cmp.Or(p.mibDir, gatectl.MIBDir))
	if err != nil {
		p.env.Logger.Error("system: SNMP descriptions not readable", "error", err)
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+mibsName+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if _, err = w.Write(data); err != nil {
		p.env.Logger.Warn("system: download of the SNMP descriptions interrupted", "error", err)
	}
}

func mibArchive(dir string) ([]byte, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, os.ErrNotExist
	}
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	add := func(path string) error {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		entry, err := z.CreateHeader(&zip.FileHeader{Name: filepath.Base(path), Method: zip.Deflate, Modified: info.ModTime().UTC()})
		if err == nil {
			_, err = io.Copy(entry, file)
		}
		return err
	}
	for _, path := range paths {
		if err = add(path); err != nil {
			return nil, err
		}
	}
	err = z.Close()
	return out.Bytes(), err
}

// documentSNMP is the topic of the system documentation.
func documentSNMP(w *systemdoc.Writer, t translate, s *gatectl.SNMP) {
	intro := "systemdoc.sys.snmp_intro"
	if s.Foreign {
		intro = "systemdoc.sys.snmp_foreign"
	}
	w.Topic(t("system.snmp"), t(intro))
	yes := func(v bool) string {
		if v {
			return t("systemdoc.yes")
		}
		return t("systemdoc.no")
	}
	rows := [][2]string{{t("systemdoc.sys.snmp_enabled"), yes(s.Enabled)}}
	if s.Enabled && !s.Foreign {
		user := t("systemdoc.none")
		if s.User != "" {
			user = s.User + ", HMAC-" + snmpHash(s.Hash) + ", AES-128"
		}
		rows = append(rows, [2]string{t("system.snmp_sources"), strings.Join(s.Sources, ", ")}, [2]string{t("system.snmp_port"), "UDP " + strconv.Itoa(s.Port)},
			[2]string{t("systemdoc.sys.snmp_v3"), user}, [2]string{t("system.snmp_v2c"), yes(s.V2c)}, [2]string{t("system.snmp_arp"), yes(s.ARP)})
	}
	w.Details(rows)
}

type translate = func(string, ...any) string

var snmpTmpl = pageTemplate(`{{template "messages" .}}
{{with .Data.Info}}{{if not .SNMP}}<p class="hint">{{$.L.T "system.snmp_unknown"}}</p>{{end}}{{with .SNMP}}{{if .Foreign}}<div class="flash warn state">{{if .Enabled}}{{$.L.T "system.snmp_foreign_on"}}{{else}}{{$.L.T "system.snmp_foreign_off"}}{{end}}</div>{{else}}
<form method="post" action="/modules/system/snmp/set" class="card" id="snmp" data-draft autocomplete="off">{{template "csrf" $}}
<input type="hidden" name="_draft" value="1"><input type="hidden" name="_title" value="{{$.L.T "system.snmp"}}">
{{range $name, $value := snmpValues .}}<input type="hidden" name="old_{{$name}}" value="{{$value}}">{{end}}
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr class="group"><th colspan="2" scope="colgroup">{{$.L.T "system.snmp"}}<span class="note">{{$.L.T "system.snmp_hint"}}</span></th></tr>
{{if and .Enabled .V2c}}<tr><td colspan="2"><div class="flash warn state">{{$.L.T "system.snmp_v2c_active"}}</div></td></tr>{{end}}
<tr><th scope="row"><label for="snmp_enabled">{{$.L.T "system.snmp_enabled"}}</label><span class="note">{{$.L.T "system.snmp_enabled_hint"}}</span></th><td><input type="checkbox" id="snmp_enabled" name="snmp_enabled" value="1" class="switch"{{if .Enabled}} checked{{end}}></td></tr>
<tr><th scope="row"><label for="snmp_sources">{{$.L.T "system.snmp_sources"}}</label><span class="note">{{$.L.T "system.snmp_sources_hint"}}</span></th><td><textarea id="snmp_sources" name="snmp_sources" rows="{{rows .Sources}}" class="mono" spellcheck="false" maxlength="2000">{{lines .Sources}}</textarea></td></tr>
<tr><th scope="row"><label for="snmp_user">{{$.L.T "system.snmp_user"}}</label><span class="note">{{$.L.T "system.snmp_user_hint"}}</span></th><td><input type="text" id="snmp_user" name="snmp_user" value="{{.User}}" class="mono" spellcheck="false" maxlength="32" autocomplete="off"></td></tr>
<tr><th scope="row"><label for="snmp_hash">{{$.L.T "system.snmp_hash"}}</label><span class="note">{{$.L.T "system.snmp_hash_hint"}}</span></th><td><select id="snmp_hash" name="snmp_hash">{{$h := .Hash}}{{range snmpHashes}}<option value="{{.}}"{{if eq . $h}} selected{{end}}>{{snmpHash .}}</option>{{end}}</select></td></tr>
<tr><th scope="row"><label for="snmp_auth_password">{{$.L.T "system.snmp_auth"}}</label><span class="note{{if .User}} keep{{end}}">{{if .User}}{{$.L.T "system.snmp_kept_user"}}{{else}}{{$.L.T "system.snmp_secret_hint"}}{{end}}</span></th><td><input type="password" id="snmp_auth_password" name="snmp_auth_password" minlength="12" maxlength="64" autocomplete="new-password"></td></tr>
<tr><th scope="row"><label for="snmp_enc_password">{{$.L.T "system.snmp_enc"}}</label><span class="note">{{$.L.T "system.snmp_enc_hint"}}</span><span class="note{{if .User}} keep{{end}}">{{if .User}}{{$.L.T "system.snmp_kept_user"}}{{else}}{{$.L.T "system.snmp_secret_hint"}}{{end}}</span></th><td><input type="password" id="snmp_enc_password" name="snmp_enc_password" minlength="12" maxlength="64" autocomplete="new-password"></td></tr>
<tr><th scope="row"><label for="snmp_location">{{$.L.T "system.snmp_location"}}</label></th><td><input type="text" id="snmp_location" name="snmp_location" value="{{.Location}}" maxlength="200"></td></tr>
<tr><th scope="row"><label for="snmp_contact">{{$.L.T "system.snmp_contact"}}</label></th><td><input type="text" id="snmp_contact" name="snmp_contact" value="{{.Contact}}" maxlength="200"></td></tr>
<tr><th scope="row">{{$.L.T "system.snmp_mibs"}}<span class="note">{{$.L.T "system.snmp_mibs_hint"}}</span></th><td><a class="button" href="/modules/system/snmp/mibs" download>{{$.L.T "system.snmp_mibs_get"}}</a></td></tr>
</tbody></table>
<details class="advanced">{{$.Advanced}}
<table class="props"><colgroup><col class="key"><col></colgroup><tbody>
<tr><th scope="row"><label for="snmp_port">{{$.L.T "system.snmp_port"}}</label></th><td><input type="number" id="snmp_port" name="snmp_port" data-default="161" min="1" max="65535" required value="{{.Port}}" class="num"></td></tr>
<tr><th scope="row"><label for="snmp_arp">{{$.L.T "system.snmp_arp"}}</label><span class="note">{{$.L.T "system.snmp_arp_hint"}}</span></th><td><input type="checkbox" id="snmp_arp" name="snmp_arp" value="1" class="switch" data-default=""{{if .ARP}} checked{{end}}></td></tr>
<tr><th scope="row"><label for="snmp_v2c">{{$.L.T "system.snmp_v2c"}}</label><span class="note">{{$.L.T "system.snmp_v2c_hint"}}</span></th><td><input type="checkbox" id="snmp_v2c" name="snmp_v2c" value="1" class="switch" data-default=""{{if .V2c}} checked{{end}}></td></tr>
<tr><th scope="row"><label for="community_password">{{$.L.T "system.snmp_community"}}</label><span class="note{{if .V2c}} keep{{end}}">{{if .V2c}}{{$.L.T "system.snmp_kept"}}{{else}}{{$.L.T "system.snmp_community_hint"}}{{end}}</span></th><td><input type="password" id="community_password" name="community_password" minlength="12" maxlength="64" data-default="" autocomplete="new-password"></td></tr>
</tbody></table></details>
{{template "savebar" $}}
</form>
{{end}}{{end}}{{end}}`)

// snmpHash is the name of a method as monitoring systems show it.
func snmpHash(name string) string { return "SHA-" + strings.TrimPrefix(name, "sha") }
