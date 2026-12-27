// Package tunnel adapts named Iroh services to HTTP's connection interfaces.
package tunnel

import (
	"context"
	"net"

	"rtr/internal/manifest"
)

type Network interface {
	Listener(via, bind string) net.Listener
	Dial(context.Context, manifest.Proxy) (net.Conn, error)
	Close()
}
