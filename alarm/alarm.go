// Package alarm follows states that need attention at once. A state is an
// alarm only when it lasts, and its end is reported only when it stays away:
// a service that restarts or a link that flaps does not send a series of
// messages. gatectl follows the states of the system with it, the products
// all states they report by e-mail.
package alarm

import (
	"slices"
	"time"
)

const (
	// Hold is how long a state must be gone before its alarm ends.
	Hold = 5 * time.Minute
	// gap ends the wait for an alarm: the watch did not run in between.
	gap = 5 * time.Minute
)

// Alarm is a state that needs attention.
type Alarm struct {
	Event string `json:"event"`         // kind of the system event it belongs to
	Key   string `json:"key,omitempty"` // tells the states of one kind apart
	// Detail is the detail of the system event. It may change while the
	// state lasts.
	Detail string `json:"detail,omitempty"`
	// Delay is how long the state must last before it is an alarm.
	Delay time.Duration `json:"delay,omitempty"`
	// Once marks something that happened, for example a loss of messages:
	// its end is not reported.
	Once bool `json:"once,omitempty"`
}

// Item is a followed state.
type Item struct {
	Alarm
	Since  time.Time `json:"since"`
	Last   time.Time `json:"last"` // last time the state was found
	Raised bool      `json:"raised,omitempty"`
}

// List are the followed states.
type List []Item

// Update takes over the states found at now. With complete false some could
// not be read: then no alarm ends. It returns what changed; a state is an
// alarm when it is found a second time and has lasted its delay.
func (l *List) Update(found []Alarm, complete bool, now time.Time) (begun, ended []Item) {
	var next List
	for _, item := range *l {
		i := slices.IndexFunc(found, func(a Alarm) bool { return a.Event == item.Event && a.Key == item.Key })
		switch {
		case i >= 0:
			if !item.Raised && now.Sub(item.Last) > gap {
				item.Since = now
			} else if !item.Raised && now.Sub(item.Since) >= found[i].Delay {
				item.Raised = true
				begun = append(begun, Item{Alarm: found[i], Since: item.Since, Last: now, Raised: true})
			}
			item.Alarm, item.Last = found[i], now
		case !item.Raised:
			if complete {
				continue
			}
		case complete && now.Sub(item.Last) >= Hold:
			if !item.Once {
				ended = append(ended, item)
			}
			continue
		}
		next = append(next, item)
	}
	for _, a := range found {
		if !slices.ContainsFunc(next, func(i Item) bool { return a.Event == i.Event && a.Key == i.Key }) {
			next = append(next, Item{Alarm: a, Since: now, Last: now})
		}
	}
	*l = next
	return begun, ended
}

// Raised returns the alarms.
func (l List) Raised() []Item {
	return slices.DeleteFunc(slices.Clone([]Item(l)), func(i Item) bool { return !i.Raised })
}
