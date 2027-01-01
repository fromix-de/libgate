package system

import (
	"context"

	"github.com/fromix-de/libgate/gatectl"
)

// SetOutbound sets the outgoing destinations of the product in the packet filter.
func (p *page) SetOutbound(ctx context.Context, destinations gatectl.Outbound) error {
	_, err := p.client.Call(ctx, gatectl.Request{Op: gatectl.OpOutbound, Actor: "system", Outbound: &destinations})
	return err
}
