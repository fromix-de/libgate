package webui

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

func TestZoneSelect(t *testing.T) {
	seen := map[string]bool{}
	for _, g := range zoneGroups {
		for _, z := range g.Zones {
			if _, err := time.LoadLocation(z); err != nil || seen[z] {
				t.Errorf("%s: %v, twice %v", z, err, seen[z])
			}
			seen[z] = true
		}
	}
	for _, c := range []struct {
		current string
		local   bool
	}{{"Europe/Berlin", false}, {"UTC", false}, {"Local", true}, {"Asia/Kathmandu", false}} {
		html, err := Page{}.ZoneSelect("zone", c.current, c.local)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(html), " selected"); n != 1 {
			t.Errorf("%s: %d selected", c.current, n)
		}
		if strings.Contains(string(html), `value="Local"`) != c.local {
			t.Errorf("%s: local", c.current)
		}
	}
}
