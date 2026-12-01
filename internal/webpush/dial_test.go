package webpush

import (
	"context"
	"net"
)

// netDialer sends every connection to the test server.
type netDialer struct{ addr string }

func (d *netDialer) dial(ctx context.Context, network, _ string) (net.Conn, error) {
	var nd net.Dialer
	return nd.DialContext(ctx, network, d.addr)
}
