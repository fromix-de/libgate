package settings

import (
	"testing"
	"time"
)

func TestFormatDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0s", 8 * time.Hour: "8h", 15 * time.Minute: "15m", 90 * time.Minute: "1h30m",
		90 * time.Second: "1m30s", time.Second: "1s"} {
		if got := FormatDuration(d); got != want {
			t.Errorf("%s: %s", d, got)
		}
	}
}
