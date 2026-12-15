package resolution

import (
	"context"

	wire "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"
)

// ObserveCaller asks the resolver endpoint how it bound this client, under the
// same server trust as Resolve. It changes nothing at the runtime.
func (c *Client) ObserveCaller(ctx context.Context) (wire.CallerObservation, error) {
	return wire.NewCallerClient(contextTransport{ctx, c.transport}).Observe()
}
