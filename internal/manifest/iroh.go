package manifest

import (
	"encoding/hex"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/dector/kdly"
)

const IrohPrefix = "iroh://"

type Identity struct {
	KeyFile string
	Public  bool
	Port    uint16
	Peers   map[string]Peer
}

type Peer struct {
	ID        string
	Addresses []string
}

// @pure
func validName(s string) bool { return len(s) <= 255 && validHostname(s) && !strings.Contains(s, ".") }

// @pure
func singleString(n kdly.Node) bool {
	return len(n.Arguments) == 1 && n.Arguments[0].Type == kdly.ValueTypeString && n.Arguments[0].Value != "" && len(n.Properties) == 0 && len(n.Children) == 0
}

// @pure
func (m *Manifest) addIdentity(n kdly.Node) error {
	if len(n.Arguments) != 1 || n.Arguments[0].Type != kdly.ValueTypeString || !validName(n.Arguments[0].Value) {
		return fmt.Errorf("iroh requires one identity name")
	}
	name := n.Arguments[0].Value
	if m.Identities == nil {
		m.Identities = make(map[string]Identity)
	}
	if _, ok := m.Identities[name]; ok {
		return fmt.Errorf("duplicate iroh identity %q", name)
	}
	cfg := Identity{Peers: make(map[string]Peer)}
	seenPublic := false
	for _, p := range n.Properties {
		switch p.Key {
		case "public":
			if seenPublic || p.Value.Type != kdly.ValueTypeBoolean {
				return fmt.Errorf("iroh public must be a single boolean")
			}
			seenPublic = true
			cfg.Public = p.Value.Value == "true"
		case "port":
			port, err := strconv.ParseUint(p.Value.Value, 10, 16)
			if err != nil || port == 0 || cfg.Port != 0 || p.Value.Type != kdly.ValueTypeNumber {
				return fmt.Errorf("iroh port must be a single integer between 1 and 65535")
			}
			cfg.Port = uint16(port)
		default:
			return fmt.Errorf("unknown iroh property %q", p.Key)
		}
	}
	for _, c := range n.Children {
		switch c.Name {
		case "key-file":
			if !singleString(c) || cfg.KeyFile != "" {
				return fmt.Errorf("iroh requires one key-file path")
			}
			cfg.KeyFile = c.Arguments[0].Value
		case "peer":
			alias, peer, err := parsePeer(c)
			if err != nil {
				return err
			}
			if _, ok := cfg.Peers[alias]; ok {
				return fmt.Errorf("duplicate peer %q", alias)
			}
			cfg.Peers[alias] = peer
		default:
			return fmt.Errorf("unknown iroh node %q", c.Name)
		}
	}
	if cfg.KeyFile == "" {
		return fmt.Errorf("iroh %s requires key-file", name)
	}
	m.Identities[name] = cfg
	return nil
}

// @pure
func parsePeer(c kdly.Node) (string, Peer, error) {
	if len(c.Arguments) != 2 || c.Arguments[0].Type != kdly.ValueTypeString || !validName(c.Arguments[0].Value) ||
		c.Arguments[1].Type != kdly.ValueTypeString || len(c.Properties) != 0 {
		return "", Peer{}, fmt.Errorf("peer requires a name and endpoint ID")
	}
	alias := c.Arguments[0].Value
	peer := Peer{ID: strings.ToLower(c.Arguments[1].Value)}
	if _, err := hex.DecodeString(peer.ID); err != nil || len(peer.ID) != 64 {
		return "", Peer{}, fmt.Errorf("peer %s requires a 64-digit hex endpoint ID", alias)
	}
	for _, a := range c.Children {
		if a.Name != "address" || !singleString(a) {
			return "", Peer{}, fmt.Errorf("peer %s accepts only address entries", alias)
		}
		addr, err := netip.ParseAddrPort(a.Arguments[0].Value)
		if err != nil || addr.Port() == 0 || addr.Addr().IsUnspecified() || addr.Addr().Zone() != "" {
			return "", Peer{}, fmt.Errorf("peer %s requires a direct IP:port", alias)
		}
		peer.Addresses = append(peer.Addresses, addr.String())
	}
	return alias, peer, nil
}

// @pure
func identityName(ids map[string]Identity, via string) (string, error) {
	if via == "" && len(ids) == 1 {
		for name := range ids {
			return name, nil
		}
	}
	if via == "" {
		return "", fmt.Errorf("specify via for iroh route")
	}
	if _, ok := ids[via]; !ok {
		return "", fmt.Errorf("unknown iroh identity %q", via)
	}
	return via, nil
}

// @pure
func (p Proxy) Destination() (peer, service string) {
	peer, service, _ = strings.Cut(strings.TrimPrefix(p.Upstream, IrohPrefix), "/")
	return
}

// @pure
func (l Listener) UsesIroh() bool {
	if l.Via != "" {
		return true
	}
	for _, p := range l.Proxies {
		if p.Via != "" {
			return true
		}
	}
	return false
}

// @pure
func (l *Listener) resolveIroh(ids map[string]Identity) error {
	if strings.HasPrefix(l.Bind, IrohPrefix) {
		if !validName(strings.TrimPrefix(l.Bind, IrohPrefix)) {
			return fmt.Errorf("invalid iroh service %q", l.Bind)
		}
		via, err := identityName(ids, l.Via)
		if err != nil {
			return err
		}
		l.Via = via
		if len(l.Allow) == 0 {
			return fmt.Errorf("%s requires at least one allow", l.Bind)
		}
		for _, alias := range l.Allow {
			if _, ok := ids[via].Peers[alias]; !ok {
				return fmt.Errorf("unknown allowed peer %q on %s", alias, via)
			}
		}
	} else if l.Via != "" || len(l.Allow) != 0 {
		return fmt.Errorf("listener via and allow require an iroh service")
	}
	for i := range l.Proxies {
		p := &l.Proxies[i]
		if !strings.HasPrefix(p.Upstream, IrohPrefix) {
			if p.Via != "" {
				return fmt.Errorf("proxy via requires iroh upstream")
			}
			continue
		}
		via, err := identityName(ids, p.Via)
		if err != nil {
			return err
		}
		p.Via = via
		alias, service := p.Destination()
		peer, ok := ids[via].Peers[alias]
		if !ok || !validName(service) {
			return fmt.Errorf("invalid iroh destination %q on %s", p.Upstream, via)
		}
		if !ids[via].Public && len(peer.Addresses) == 0 {
			return fmt.Errorf("private iroh peer %s requires an address to dial", alias)
		}
	}
	return nil
}
