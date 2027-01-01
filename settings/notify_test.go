package settings

import (
	"strings"
	"testing"
)

// events are the notification events of a product.
var events = []string{EventNewHosts, "backup"}

func TestNotifyValidation(t *testing.T) {
	valid := DefaultNotify(events)
	valid.Enabled = true
	valid.Recipients = []string{"it@example.org", "soc@example.org"}
	valid.Subject = "{product} auf {hostname}: {count}"
	if err := valid.Validate(events); err != nil {
		t.Fatalf("valid values rejected: %v", err)
	}
	cases := map[string]func(*NotifyValues){
		"time":            func(n *NotifyValues) { n.Time = "7 Uhr" },
		"no recipient":    func(n *NotifyValues) { n.Recipients = nil },
		"display name":    func(n *NotifyValues) { n.Recipients = []string{"IT <it@example.org>"} },
		"bad address":     func(n *NotifyValues) { n.Recipients = []string{"it@"} },
		"bad sender":      func(n *NotifyValues) { n.Sender = "proxy" },
		"unknown event":   func(n *NotifyValues) { n.Events = []string{"new_hosts", "reboot"} },
		"repeated event":  func(n *NotifyValues) { n.Events = []string{"new_hosts", "new_hosts"} },
		"subject newline": func(n *NotifyValues) { n.Subject = "a\r\nBcc: x@example.org" },
		"placeholder":     func(n *NotifyValues) { n.Body = "{hostnme}" },
		"body size":       func(n *NotifyValues) { n.Body = strings.Repeat("x", maxBodySize+1) },
	}
	for name, change := range cases {
		values := valid
		values.Recipients = append([]string(nil), valid.Recipients...)
		change(&values)
		if values.Validate(events) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestFillPlaceholders(t *testing.T) {
	got := FillPlaceholders("{product} {count} {other} {x", map[string]string{"product": "gate", "count": "3"})
	if got != "gate 3 {other} {x" {
		t.Errorf("FillPlaceholders = %q", got)
	}
}
