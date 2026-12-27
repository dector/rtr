//go:build iroh && !cgo

package tunnel

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"time"

	"github.com/tmc/go-iroh/iroh"
	"github.com/tmc/go-iroh/key"
	"github.com/tmc/go-iroh/netaddr"
	"github.com/tmc/go-iroh/relay"

	"rtr/internal/manifest"
)

type endpoint struct {
	local     *iroh.Endpoint
	publisher *iroh.PkarrPublisher
	peers     map[string]netaddr.EndpointAddr
	services  map[string]*service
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
	if cfg.Public {
		ep.publisher, err = iroh.N0PkarrPublisher(sk, nil)
		if err != nil {
			return nil, err
		}
		lookup := new(iroh.AddressLookupServices)
		lookup.AddPublisher(ep.publisher)
		lookup.AddResolver(iroh.N0DNSAddressLookup(nil))
		opts = append(opts, iroh.WithAddressLookup(lookup), iroh.WithRelayMode(relay.ModeDefault()))
	} else {
		opts = append(opts, iroh.WithoutRelayTransports())
	}
	ep.local, err = iroh.Bind(context.Background(), opts...)
	if err != nil {
		if ep.publisher != nil {
			ep.publisher.Close()
		}
		return nil, fmt.Errorf("bind UDP port %d: %w", cfg.Port, err)
	}
	return ep, nil
}

// @io
func (ep *endpoint) close() {
	ep.local.Shutdown(context.Background())
	if ep.publisher != nil {
		ep.publisher.Close()
	}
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
