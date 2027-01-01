package system

import (
	"regexp"
	"slices"
	"strings"
)

// outboundRule sums up the loaded rules with the same label that let traffic
// out. pfctl prints one rule for each combination of a list.
type outboundRule struct {
	label                           string
	users, protocols, tables, ports []string
}

var (
	ruleLabel    = regexp.MustCompile(` label "([^"]*)"`)
	ruleProtocol = regexp.MustCompile(` proto (\S+)`)
	ruleUser     = regexp.MustCompile(` user = (\S+)`)
	ruleTable    = regexp.MustCompile(` to <([^>]+)>`)
	// The port of the destination follows "to"; a source port comes before.
	rulePort = regexp.MustCompile(` to \S+ port (?:= )?(\S+)`)
)

// outbound reads the outgoing pass rules from the output of pfctl -s rules.
// A rule without a label is listed on its own with its text.
func outbound(rules string) []*outboundRule {
	var list []*outboundRule
	for line := range strings.SplitSeq(rules, "\n") {
		if !strings.HasPrefix(line, "pass out ") {
			continue
		}
		o := &outboundRule{label: line}
		if m := ruleLabel.FindStringSubmatch(line); m != nil {
			o.label = m[1]
		}
		if i := slices.IndexFunc(list, func(other *outboundRule) bool { return other.label == o.label }); i >= 0 {
			o = list[i]
		} else {
			list = append(list, o)
		}
		for _, f := range []struct {
			pattern *regexp.Regexp
			values  *[]string
		}{{ruleProtocol, &o.protocols}, {ruleUser, &o.users}, {ruleTable, &o.tables}, {rulePort, &o.ports}} {
			if m := f.pattern.FindStringSubmatch(line); m != nil && !slices.Contains(*f.values, m[1]) {
				*f.values = append(*f.values, m[1])
			}
		}
	}
	return list
}

// everywhere is the entry gatectl writes for a service without known
// addresses.
const everywhere = "0.0.0.0/0"

const everywhere6 = "::/0" // written beside it

// addresses returns the allowed destinations of the rule from the loaded
// tables; every reports a rule open to all addresses.
func (o *outboundRule) addresses(tables map[string][]string) (hosts []string, every bool) {
	for _, table := range o.tables {
		for _, host := range tables[table] {
			every = every || host == everywhere || host == everywhere6
			if !slices.Contains(hosts, host) {
				hosts = append(hosts, host)
			}
		}
	}
	return hosts, every || len(o.tables) == 0
}
