package webui

import (
	"testing"
	"testing/fstest"

	"github.com/fromix-de/libgate/i18n"
)

func TestOverviewState(t *testing.T) {
	catalog, err := i18n.Load(fstest.MapFS{}, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	translator := catalog.Translator("en")
	cases := []struct {
		hosts, tasks int
		state, line  string
	}{
		{0, 0, "calm", "No anomalies, no open tasks"},
		{0, 1, "tasks", "No anomalies, 1 open task"},
		{0, 9, "tasks", "No anomalies, 9 open tasks"},
		{1, 0, "alert", "1 host flagged"},
		{2, 9, "alert", "2 hosts flagged, 9 open tasks"},
	}
	for _, tc := range cases {
		if state, line := OverviewState(translator, tc.hosts, tc.tasks); state != tc.state || line != tc.line {
			t.Errorf("overviewState(%d, %d) = %q, %q", tc.hosts, tc.tasks, state, line)
		}
	}
}
