//go:build iroh && cgo && linux && (amd64 || arm64)

package tunnel

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	iroh "git.coopcloud.tech/decentral1se/iroh-go"

	"rtr/internal/manifest"
)

const protocol = "rtr/http/1"
const handshakeTimeout = 15 * time.Second

type network map[string]*endpoint
type endpoint struct {
	local    *iroh.Endpoint
	peers    map[string]*iroh.EndpointAddr
	services map[string]*service
}

// @io
func Open(m manifest.Manifest) (Network, error) {
	// Check all keys before any public endpoint can publish a duplicate private identity.
	keys := make(map[string][]byte)
	owners := make(map[[ed25519.SeedSize]byte]string)
	for name, cfg := range m.Identities {
		key, err := os.ReadFile(cfg.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("iroh %s: %w", name, err)
		}
		if len(key) != ed25519.SeedSize {
			return nil, fmt.Errorf("expected 32-byte key from rtr keygen in %s", cfg.KeyFile)
		}
		seed := [ed25519.SeedSize]byte(key)
		if other, found := owners[seed]; found {
			return nil, fmt.Errorf("iroh %s and %s share a private key", name, other)
		}
		owners[seed] = name
		keys[name] = key
	}
	n := network{}
	for name, cfg := range m.Identities {
		ep, err := bind(cfg, keys[name])
		if err != nil {
			n.Close()
			return nil, fmt.Errorf("iroh %s: %w", name, err)
		}
		n[name] = ep
	}
	for _, l := range m.Listeners {
		if l.Via == "" {
			continue
		}
		ep := n[l.Via]
		s := &service{
			name:     serviceAddr(l.Via + ":" + l.Bind),
			allowed:  map[string]bool{},
			incoming: make(chan net.Conn),
			done:     make(chan struct{}),
		}
		for _, alias := range l.Allow {
			s.allowed[m.Identities[l.Via].Peers[alias].ID] = true
		}
		ep.services[l.Bind] = s
	}
	for _, ep := range n {
		go ep.accept()
	}
	return n, nil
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
func (n network) Close() {
	for _, ep := range n {
		for _, s := range ep.services {
			s.Close()
		}
		ep.local.Close()
	}
}

// @pure
func (n network) Listener(via, bind string) net.Listener { return n[via].services[bind] }

type serviceAddr string

// @pure
func (a serviceAddr) Network() string { return "iroh" }

// @pure
func (a serviceAddr) String() string { return string(a) }

type service struct {
	name     serviceAddr
	allowed  map[string]bool
	incoming chan net.Conn
	done     chan struct{}
	once     sync.Once
}

// @pure
func (s *service) Addr() net.Addr { return s.name }

// @io
func (s *service) Accept() (net.Conn, error) {
	select {
	case c := <-s.incoming:
		return c, nil
	case <-s.done:
		return nil, net.ErrClosed
	}
}

// @io
func (s *service) Close() error {
	s.once.Do(func() { close(s.done) })
	return nil
}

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

// Each HTTP keep-alive connection uses one bidirectional stream. Its encrypted
// preface is a one-byte length and service name; the peer never supplies a target address.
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
	recv := stream.Recv()
	length, err := recv.ReadExact(1)
	if err != nil || len(length) != 1 || length[0] == 0 {
		reject()
		return
	}
	name, err := recv.ReadExact(uint32(length[0]))
	s := ep.services[manifest.IrohPrefix+string(name)]
	if err != nil || s == nil || !s.allowed[conn.RemoteId().String()] {
		reject()
		return
	}
	if !timer.Stop() {
		return
	}
	c := bridge(conn, stream)
	select {
	case s.incoming <- c:
	case <-s.done:
		c.Close()
	}
}

// @io
func (n network) Dial(ctx context.Context, p manifest.Proxy) (net.Conn, error) {
	ep := n[p.Via]
	alias, name := p.Destination()
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	ready := make(chan result)
	// The native handshake doesn't accept a Go context. Close late results.
	go func() {
		c, err := ep.connect(alias, name)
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
func (ep *endpoint) connect(alias, name string) (net.Conn, error) {
	conn, err := ep.local.Connect(ep.peers[alias], []byte(protocol))
	if err != nil {
		return nil, err
	}
	stream, err := conn.OpenBi()
	if err == nil {
		err = stream.Send().WriteAll(append([]byte{byte(len(name))}, name...))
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
	return &streamConn{Conn: app, native: conn}
}

// Bound shutdown even when the remote peer has stopped consuming writes.
type streamConn struct {
	net.Conn
	native *iroh.Connection
	once   sync.Once
}

// @io
func (c *streamConn) Close() error {
	c.once.Do(func() { time.AfterFunc(5*time.Second, func() { c.native.Close(0, nil) }) })
	return c.Conn.Close()
}
