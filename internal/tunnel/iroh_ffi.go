//go:build iroh && cgo && linux && (amd64 || arm64)

package tunnel

import (
	"context"
	"fmt"
	"io"
	"net"
	"time"

	iroh "git.coopcloud.tech/decentral1se/iroh-go"

	"rtr/internal/manifest"
)

type endpoint struct {
	local    *iroh.Endpoint
	peers    map[string]*iroh.EndpointAddr
	services map[string]*service
}

// @io
func bind(cfg manifest.Identity, key []byte) (*endpoint, error) {
	ep := &endpoint{peers: map[string]*iroh.EndpointAddr{}, services: map[string]*service{}}
	for alias, peer := range cfg.Peers {
		id, err := iroh.EndpointIdFromString(peer.ID)
		if err != nil {
			return nil, fmt.Errorf("invalid endpoint ID for %s: %w", alias, err)
		}
		ep.peers[alias] = iroh.NewEndpointAddr(id, nil, peer.Addresses)
	}
	b := iroh.NewEndpointBuilder()
	if cfg.Public {
		b.ApplyN0()
	} else {
		b.ApplyMinimal()
		b.RelayMode(iroh.RelayModeDisabled())
	}
	if err := b.SecretKey(key); err != nil {
		return nil, err
	}
	b.Alpns([][]byte{[]byte(protocol)})
	if cfg.Port != 0 {
		for _, host := range []string{"0.0.0.0", "[::]"} {
			if err := b.BindAddr(fmt.Sprintf("%s:%d", host, cfg.Port)); err != nil {
				return nil, err
			}
		}
	}
	local, err := b.Bind()
	if err != nil {
		return nil, fmt.Errorf("bind UDP port %d: %w", cfg.Port, err)
	}
	ep.local = local
	return ep, nil
}

// @io
func (ep *endpoint) close() { ep.local.Close() }

// @io
func (ep *endpoint) accept() {
	for {
		in := ep.local.AcceptNext()
		if in == nil || *in == nil {
			return
		}
		go ep.handle(*in)
	}
}

// @io
func (ep *endpoint) handle(in *iroh.Incoming) {
	pending, err := in.Accept()
	if err != nil {
		return
	}
	conn, err := pending.Connect()
	if err != nil {
		return
	}
	reject := func() { conn.Close(1, []byte("service unavailable")) }
	timer := time.AfterFunc(handshakeTimeout, reject)
	defer timer.Stop()
	stream, err := conn.AcceptBi()
	if err != nil {
		reject()
		return
	}
	s := ep.authorize(conn.RemoteId().String(), stream.Recv().ReadExact)
	if s == nil {
		reject()
		return
	}
	if timer.Stop() {
		s.deliver(bridge(conn, stream))
	}
}

// @io
func (ep *endpoint) dial(ctx context.Context, alias string, preface []byte) (net.Conn, error) {
	type result struct {
		conn net.Conn
		err  error
	}
	ready := make(chan result)
	// The native handshake doesn't accept a Go context. Close late results.
	go func() {
		c, err := ep.connect(alias, preface)
		select {
		case ready <- result{c, err}:
		case <-ctx.Done():
			if c != nil {
				c.Close()
			}
		}
	}()
	select {
	case r := <-ready:
		return r.conn, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// @io
func (ep *endpoint) connect(alias string, preface []byte) (net.Conn, error) {
	conn, err := ep.local.Connect(ep.peers[alias], []byte(protocol))
	if err != nil {
		return nil, err
	}
	stream, err := conn.OpenBi()
	if err == nil {
		err = stream.Send().WriteAll(preface)
	}
	if err != nil {
		conn.Close(1, nil)
		return nil, err
	}
	return bridge(conn, stream), nil
}

// net.Pipe supplies Go deadlines and interruptible reads for net/http. The FFI
// stream has no deadlines, so close the native connection to unblock pending IO.
// @io
func bridge(conn *iroh.Connection, stream *iroh.BiStream) net.Conn {
	app, wire := net.Pipe()
	recv, send := stream.Recv(), stream.Send()
	go func() {
		defer wire.Close()
		for {
			data, err := recv.Read(32768)
			if err != nil || len(data) == 0 {
				return
			}
			if _, err = wire.Write(data); err != nil {
				return
			}
		}
	}()
	go func() {
		defer conn.Close(0, nil)
		defer wire.Close()
		buf := make([]byte, 32768)
		for {
			n, err := wire.Read(buf)
			if n > 0 {
				if err := send.WriteAll(buf[:n]); err != nil {
					return
				}
			}
			if err != nil {
				if err == io.EOF && send.Finish() == nil {
					send.Stopped()
				}
				return
			}
		}
	}()
	return &streamConn{Conn: app, closeParent: func() { conn.Close(0, nil) }}
}
