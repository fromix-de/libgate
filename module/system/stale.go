package system

import (
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/webui"
)

// rebase prepares a change of the draft for the current state of the
// system: it is refused only when the setting it replaces has another value
// than the form showed (field "old"). Changes elsewhere, such as another
// route or renewed addresses of the packet filter, do not matter. gatectl
// receives the revision read here, so nothing can change in between.
func (p *page) rebase(r *http.Request, request *gatectl.Request) error {
	if request.Setting != nil {
		return p.settingCurrent(r, request)
	}
	if len(request.Net) == 0 && request.Source == nil && request.Clients == nil {
		return nil // these carry no revision
	}
	response, err := p.client.Call(r.Context(), gatectl.Request{Op: gatectl.OpState, Actor: request.Actor})
	if err != nil {
		return err
	}
	if response.State == nil {
		return errStale
	}
	s, current := response.State, true
	switch {
	case len(request.Net) > 0:
		request.Revision = s.Revision
		for _, form := range webui.ReplayForms(r) {
			current = current && netCurrent(s, form)
		}
	case request.Source != nil:
		request.Revision, current = s.Access.Revision, strings.Join(s.Access.Sources, ", ") == request.Source.Old
	case request.Clients != nil:
		request.Revision, current = s.Access.Revision, strings.Join(s.Access.Clients, ", ") == request.Clients.Old
	}
	if !current {
		return errStale
	}
	return nil
}

// settingCurrent refuses a setting of the system that has another value than
// the form showed (fields "old_NAME"). gatectl knows a revision of SNMP only.
func (p *page) settingCurrent(r *http.Request, request *gatectl.Request) error {
	op, detail := gatectl.OpSystem, gatectl.DetailLog
	if strings.HasSuffix(r.URL.Path, wayAction) {
		op, detail = gatectl.OpUpdateState, ""
	}
	response, err := p.client.Call(r.Context(), gatectl.Request{Op: op, Actor: request.Actor, Detail: detail})
	if err != nil {
		return err
	}
	for name, now := range settingValues(response) {
		old, sent := r.PostForm["old_"+name]
		if !sent || !changedPart(r.PostForm, name) {
			continue
		}
		// Browsers send other line ends.
		if strings.Join(strings.Fields(old[0]), " ") != strings.Join(strings.Fields(now), " ") {
			return errStale
		}
	}
	if s := response.System; request.Setting.SNMP != nil && s != nil && s.SNMP != nil {
		request.Setting.SNMP.Revision = s.SNMP.Revision
	}
	return nil
}

// settingValues returns the current values under the names of the form fields.
func settingValues(response gatectl.Response) map[string]string {
	values := map[string]string{}
	if s := response.System; s != nil {
		values = map[string]string{"hostname": s.Hostname, "domain": s.Domain, "zone": s.Zone, "servers": strings.Join(s.NTPServers, " "), "ntp_trusted": map[bool]string{true: "1"}[s.NTPTrust == gatectl.TrustYes],
			"log_host": s.LogHost, "log_port": strconv.Itoa(s.LogPort), "log_proto": s.LogProto, "log_ca": s.LogCA}
	}
	if s := response.System; s != nil && s.SNMP != nil {
		maps.Copy(values, snmpValues(s.SNMP))
	}
	if s := response.System; s != nil && s.Offsite != nil {
		maps.Copy(values, offsiteValues(s.Offsite))
	}
	if s := response.System; s != nil && s.SSH != nil {
		values["ssh_key_only"] = map[bool]string{true: "1"}[s.SSH.KeyOnly]
	}
	if u := response.Update; u != nil {
		values["mirror"] = u.Mirror
		if u.Proxy != nil {
			values["proxy_host"], values["proxy_port"], values["proxy_user"] = u.Proxy.Host, strconv.Itoa(u.Proxy.Port), u.Proxy.User
		}
	}
	return values
}

// changedPart reports whether the form changes the part a field belongs to.
// Mirror and proxy of the updates are sent apart, so that a change of one
// does not touch the other; any other form is one part.
func changedPart(form url.Values, name string) bool {
	switch {
	case name == "mirror":
		return changed(form, "mirror")
	case strings.HasPrefix(name, "proxy_"):
		return form.Get("proxy_password") != "" || changed(form, "proxy_host", "proxy_port", "proxy_user")
	}
	return true
}

// changed reports whether one of the fields differs from the value the form
// showed; a form without it counts as changed.
func changed(form url.Values, names ...string) bool {
	return slices.ContainsFunc(names, func(name string) bool {
		_, sent := form["old_"+name]
		value, old := strings.TrimSpace(form.Get(name)), strings.TrimSpace(form.Get("old_"+name))
		return !sent || value != old && !(name == "proxy_port" && value == "" && old == "0")
	})
}
