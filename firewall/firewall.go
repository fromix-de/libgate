// Package firewall keeps the packet filter of the appliance in line with the
// connections a product needs. The product enforces its policy itself, the
// packet filter is the second barrier: a failure does not undo a change, but
// it is shown and recorded, and the next call tries again.
package firewall

import (
	"context"
	"log/slog"
	"reflect"
	"sync"
	"time"

	"github.com/fromix-de/libgate/alarm"
	"github.com/fromix-de/libgate/gatectl"
	"github.com/fromix-de/libgate/settings"
	"github.com/fromix-de/libgate/store"
)

// Event is the system event of a failed transfer.
const Event = "firewall_ports"

// repeat is how often equal destinations are sent again: gatectl then also
// reads the servers of the system services again, which can be changed at the
// console.
const repeat = 5 * time.Minute

// Client passes the destinations of a product to the packet filter. Without
// one, a nil client, nothing is passed and nothing can fail.
type Client struct {
	send     func(ctx context.Context, destinations gatectl.Outbound) error
	services func() gatectl.Outbound
	logger   *slog.Logger

	mu     sync.Mutex // serialises the transfers
	sent   *gatectl.Outbound
	sentAt time.Time

	stateMu sync.Mutex
	problem string
}

// New creates a client that sends with send, on gateOS module.Set.SetOutbound.
// services returns the destinations every product needs, see Services.
func New(send func(ctx context.Context, destinations gatectl.Outbound) error, services func() gatectl.Outbound, logger *slog.Logger) *Client {
	return &Client{send: send, services: services, logger: logger}
}

// Services reads the destinations every product needs: its resolver, its mail
// relay and the directory service of the web interface.
func Services(live settings.Store) func() gatectl.Outbound {
	return func() gatectl.Outbound {
		return gatectl.Outbound{DNS: gatectl.AddrTarget(live.CommonConfig().DNS.Resolver), Mail: gatectl.AddrTarget(live.CommonBase().Mail.SMTP),
			Directory: live.Common().Directory.Target()}
	}
}

// Allow passes the connections of the product, in Proxy and Listen of own, to
// the packet filter together with the services every product needs: if they
// changed or the last transfer is older than repeat.
func (c *Client) Allow(ctx context.Context, q store.Queries, own gatectl.Outbound) {
	if c == nil {
		return
	}
	destinations := c.services()
	destinations.Proxy, destinations.Listen = own.Proxy, own.Listen
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sent != nil && reflect.DeepEqual(*c.sent, destinations) && time.Since(c.sentAt) < repeat {
		return
	}
	text := ""
	if err := c.send(ctx, destinations); err != nil {
		text, c.sent = err.Error(), nil
		c.logger.Error("passing the connections of the product to the packet filter failed", "destinations", destinations, "error", err)
	} else {
		c.sent, c.sentAt = &destinations, time.Now()
	}
	c.stateMu.Lock()
	changed := text != c.problem
	c.problem = text
	c.stateMu.Unlock()
	if changed && text != "" {
		if err := q.RecordSystemEvent(ctx, Event, text, time.Now()); err != nil {
			c.logger.Error("recording the system event failed", "kind", Event, "error", err)
		}
	}
}

// Alarms returns the alarm of a failed transfer.
func (c *Client) Alarms(context.Context) ([]alarm.Alarm, error) {
	problem := c.Problem()
	if problem == "" {
		return nil, nil
	}
	return []alarm.Alarm{{Event: Event, Detail: problem}}, nil
}

// Problem returns why the packet filter does not allow the current
// connections, or an empty text.
func (c *Client) Problem() string {
	if c == nil {
		return ""
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.problem
}
