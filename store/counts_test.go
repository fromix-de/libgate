package store

import (
	"testing"
	"time"
)

func TestHours(t *testing.T) {
	hour := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	for at, want := range map[time.Time][2]time.Duration{
		hour:                            {0, 0},
		hour.Add(1):                     {0, time.Hour},
		hour.Add(30 * time.Minute):      {0, time.Hour},
		hour.Add(time.Hour - 1):         {0, time.Hour},
		hour.Add(time.Hour):             {time.Hour, time.Hour},
		hour.Add(90*time.Minute + 1000): {time.Hour, 2 * time.Hour},
	} {
		if start, end := HourOf(at), HourCeil(at); start != hour.Add(want[0]).Unix() || end != hour.Add(want[1]).Unix() {
			t.Errorf("%v: %v to %v", at, time.Unix(start, 0).UTC(), time.Unix(end, 0).UTC())
		}
	}
}
