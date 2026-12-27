//go:build iroh && !cgo

package tunnel

import (
	"context"
	"fmt"
	"io"
	"iter"
	"net"
	"net/netip"
	"time"

	"github.com/tmc/go-iroh/dns"
	"github.com/tmc/go-iroh/iroh"
	"github.com/tmc/go-iroh/key"
	"github.com/tmc/go-iroh/netaddr"
	"github.com/tmc/go-iroh/relay"

	"rtr/internal/manifest"
)

type endpoint struct {
	local       *iroh.Endpoint
	stopPublish func()
	peers       map[string]netaddr.EndpointAddr
	services    map[string]*service
}

// @io
func bind(cfg manifest.Identity, seed []byte) (*endpoint, error) {
	ep := &endpoint{peers: map[string]netaddr.EndpointAddr{}, services: map[string]*service{}}
	for alias, peer := range cfg.Peers {
		id, err := key.ParseEndpointID(peer.ID)
		if err != nil {
			return nil, fmt.Errorf("invalid endpoint ID for %s: %w", alias, err)
		}
		addr := netaddr.NewEndpointAddr(id)
		for _, raw := range peer.Addresses {
			ip, err := netip.ParseAddrPort(raw)
			if err != nil {
				return nil, err
			}
			addr = addr.WithIP(ip)
		}
		ep.peers[alias] = addr
	}
	sk, err := key.SecretKeyFromSlice(seed)
	if err != nil {
		return nil, err
	}
	opts := []iroh.Option{
		iroh.WithSecretKey(sk),
		iroh.WithALPNs(protocol),
		iroh.WithBindAddr(netip.AddrPortFrom(netip.IPv6Unspecified(), cfg.Port)),
	}
	var publisher *iroh.PkarrPublisher
	if cfg.Public {
		pkarr, err := iroh.N0PkarrResolver(nil)
		if err != nil {
			return nil, err
		}
		publisher, err = iroh.N0PkarrPublisher(sk, nil)
		if err != nil {
			return nil, err
		}
		lookup := new(iroh.AddressLookupServices)
		lookup.AddResolver(iroh.N0DNSAddressLookup(nil))
		lookup.AddResolver(pkarr)
		opts = append(opts, iroh.WithAddressLookup(lookup), iroh.WithRelayMode(relay.ModeDefault()))
	} else {
		opts = append(opts, iroh.WithoutRelayTransports())
	}
	ep.local, err = iroh.Bind(context.Background(), opts...)
	if err != nil {
		if publisher != nil {
			publisher.Close()
		}
		return nil, fmt.Errorf("bind UDP port %d: %w", cfg.Port, err)
	}
	if publisher != nil {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		ep.stopPublish = func() {
			cancel()
			<-done
			publisher.Close()
		}
		go func() {
			defer close(done)
			// WithAddressLookup resolves peers but does not publish our endpoint.
			watch := ep.local.HomeRelayStatus()
			publishRelayChanges(func(yield func(netaddr.RelayURL) bool) {
				for status := range watch.Stream(ctx) {
					if status != nil && status.IsConnected() && !yield(status.URL) {
						return
					}
				}
			}, publisher.Publish)
		}()
	}
	return ep, nil
}

// Keep the last reachable relay published during reconnects; publish a new
// record when a different relay connects. Never publish local IP addresses.
// @io
func publishRelayChanges(relays iter.Seq[netaddr.RelayURL], publish func(dns.EndpointData)) {
	var last netaddr.RelayURL
	for url := range relays {
		if url.IsZero() || url.Equal(last) {
			continue
		}
		publish(dns.NewEndpointData(netaddr.RelayAddr{URL: url}))
		last = url
	}
}

// @io
func (ep *endpoint) close() {
	if ep.stopPublish != nil {
		ep.stopPublish()
	}
	ep.local.Shutdown(context.Background())
}

// @io
func (ep *endpoint) accept() {
	for {
		conn, err := ep.local.Accept(context.Background())
		if err != nil {
			select {
			case <-ep.local.Closed():
				return
			default:
				continue
			}
		}
		go ep.handle(conn)
	}
}

// @io
func (ep *endpoint) handle(conn *iroh.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), handshakeTimeout)
	defer cancel()
	stream, err := conn.AcceptStreamConn(ctx)
	if err != nil {
		conn.Close()
		return
	}
	deadline, _ := ctx.Deadline()
	stream.SetReadDeadline(deadline)
	s := ep.authorize(conn.RemoteID().String(), func(n uint32) ([]byte, error) {
		buf := make([]byte, n)
		_, err := io.ReadFull(stream, buf)
		return buf, err
	})
	if s == nil {
		conn.CloseWithError(1, "service unavailable")
		return
	}
	stream.SetReadDeadline(time.Time{})
	s.deliver(&streamConn{Conn: stream, closeParent: func() { conn.Close() }})
}

// @io
func (ep *endpoint) dial(ctx context.Context, alias string, preface []byte) (net.Conn, error) {
	conn, err := ep.local.Connect(ctx, ep.peers[alias], protocol)
	if err != nil {
		return nil, err
	}
	stream, err := conn.OpenStreamConn(ctx)
	if err == nil {
		deadline, _ := ctx.Deadline()
		stream.SetWriteDeadline(deadline)
		_, err = stream.Write(preface)
		stream.SetWriteDeadline(time.Time{})
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &streamConn{Conn: stream, closeParent: func() { conn.Close() }}, nil
}
