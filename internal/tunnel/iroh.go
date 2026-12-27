//go:build iroh && (!cgo || (linux && (amd64 || arm64)))

package tunnel

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"rtr/internal/manifest"
)

const protocol = "rtr/http/1"
const handshakeTimeout = 15 * time.Second

type network map[string]*endpoint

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
func (n network) Close() {
	for _, ep := range n {
		for _, s := range ep.services {
			s.Close()
		}
		ep.close()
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

// Each HTTP keep-alive connection uses one bidirectional stream. Its encrypted
// preface is a one-byte length and service name; the peer never supplies a target address.
// @io
func (ep *endpoint) authorize(remoteID string, readExact func(uint32) ([]byte, error)) *service {
	length, err := readExact(1)
	if err != nil || len(length) != 1 || length[0] == 0 {
		return nil
	}
	name, err := readExact(uint32(length[0]))
	s := ep.services[manifest.IrohPrefix+string(name)]
	if err != nil || s == nil || !s.allowed[remoteID] {
		return nil
	}
	return s
}

// @io
func (s *service) deliver(c net.Conn) {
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
	return ep.dial(ctx, alias, append([]byte{byte(len(name))}, name...))
}

type streamConn struct {
	net.Conn
	closeParent func()
	once        sync.Once
}

// Give QUIC time to flush the final HTTP response, but bound shutdown
// even if the peer stops reading.
// @io
func (c *streamConn) Close() error {
	c.once.Do(func() { time.AfterFunc(5*time.Second, c.closeParent) })
	return c.Conn.Close()
}
