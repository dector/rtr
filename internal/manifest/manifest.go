package manifest

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/dector/kdly"
)

// Manifest describes the HTTP listeners and their upstreams.
type Manifest struct {
	Identities map[string]Identity
	Listeners  []Listener
	Admin      Admin
}

// Admin configures the optional loopback management server.
type Admin struct {
	Enabled bool
	Port    int
}

// Listener serves one or more proxies on a normalized bind address.
type Listener struct {
	Via     string   `json:"-"`
	Allow   []string `json:"-"`
	Bind    string   `json:"bind"`
	Proxies []Proxy  `json:"proxies"`
}

// Proxy forwards to an HTTP upstream, optionally filtering by hostname.
type Proxy struct {
	Via      string   `json:"-"`
	Upstream string   `json:"to"`
	Hosts    []string `json:"hosts,omitempty"`
}

// Parse reads and validates a KDL manifest without opening listeners or resolving DNS.
// @pure
func Parse(input string) (Manifest, error) {
	doc, err := kdly.NewParser().WithAllowDuplicateProperties().WithNoTypeAnnotations().WithNoComments().Parse(input)
	if err != nil {
		return Manifest{}, fmt.Errorf("parse manifest: %w", err)
	}

	var m Manifest
	for i, n := range doc.Nodes {
		if n.Name == "iroh" {
			if err := m.addIdentity(n); err != nil {
				return Manifest{}, fmt.Errorf("manifest node %d: %w", i+1, err)
			}
		}
	}
	seen := make(map[[2]string]bool)
	adminSeen := false
	for i, node := range doc.Nodes {
		if node.Name == "iroh" {
			continue
		}
		if node.Name == "admin" {
			if adminSeen {
				return Manifest{}, fmt.Errorf("manifest node %d: duplicate admin node", i+1)
			}
			m.Admin, err = parseAdmin(node)
			if err != nil {
				return Manifest{}, fmt.Errorf("manifest node %d: %w", i+1, err)
			}
			adminSeen = true
			continue
		}
		listener, err := parseListener(node, m.Identities)
		if err != nil {
			return Manifest{}, fmt.Errorf("manifest node %d: %w", i+1, err)
		}
		key := [2]string{listener.Via, listener.Bind}
		if seen[key] {
			return Manifest{}, fmt.Errorf("manifest node %d: duplicate bind address %q", i+1, listener.Bind)
		}
		seen[key] = true
		m.Listeners = append(m.Listeners, listener)
	}
	return m, nil
}

// @pure
func parseAdmin(node kdly.Node) (Admin, error) {
	if len(node.Arguments) != 0 || len(node.Children) != 0 {
		return Admin{}, fmt.Errorf("admin accepts only on and port properties")
	}
	var cfg Admin
	seenOn := false
	for _, prop := range node.Properties {
		switch prop.Key {
		case "on":
			if seenOn || prop.Value.Type != kdly.ValueTypeBoolean {
				return Admin{}, fmt.Errorf("admin requires one boolean on property")
			}
			seenOn = true
			cfg.Enabled = prop.Value.Value == "true"
		case "port":
			port, err := strconv.ParseUint(prop.Value.Value, 10, 16)
			if cfg.Port != 0 || prop.Value.Type != kdly.ValueTypeNumber || err != nil || port == 0 {
				return Admin{}, fmt.Errorf("admin port must be a single integer between 1 and 65535")
			}
			cfg.Port = int(port)
		default:
			return Admin{}, fmt.Errorf("unknown admin property %q", prop.Key)
		}
	}
	if !seenOn || (cfg.Enabled && cfg.Port == 0) {
		return Admin{}, fmt.Errorf("admin requires on and, when enabled, port")
	}
	return cfg, nil
}

// @pure
func parseListener(node kdly.Node, ids map[string]Identity) (Listener, error) {
	if node.Name != "at" {
		return Listener{}, fmt.Errorf("expected at block, got %q", node.Name)
	}
	if len(node.Arguments) != 1 || node.Arguments[0].Type != kdly.ValueTypeString {
		return Listener{}, fmt.Errorf("at requires one bind address")
	}
	listener := Listener{Bind: node.Arguments[0].Value}
	for _, p := range node.Properties {
		if p.Key != "via" || listener.Via != "" || p.Value.Type != kdly.ValueTypeString || !validName(p.Value.Value) {
			return Listener{}, fmt.Errorf("at accepts only one via identity")
		}
		listener.Via = p.Value.Value
	}
	for _, child := range node.Children {
		if child.Name == "allow" && singleString(child) {
			listener.Allow = append(listener.Allow, child.Arguments[0].Value)
			continue
		}
		proxy, err := parseProxy(child)
		if err != nil {
			return Listener{}, fmt.Errorf("at %s: %w", listener.Bind, err)
		}
		listener.Proxies = append(listener.Proxies, proxy)
	}
	if err := listener.resolveIroh(ids); err != nil {
		return Listener{}, err
	}
	return normalizeListener(listener)
}

// NormalizeListener validates and normalizes a binding without modifying the input.
// @pure
func NormalizeListener(cfg Listener) (Listener, error) {
	if cfg.UsesIroh() || len(cfg.Allow) > 0 {
		return Listener{}, fmt.Errorf("iroh routes are manifest-only")
	}
	return normalizeListener(cfg)
}

// @pure
func normalizeListener(cfg Listener) (Listener, error) {
	bind, err := routeAddress(cfg.Bind, cfg.Via, true)
	if err != nil {
		return Listener{}, fmt.Errorf("at: %w", err)
	}
	if len(cfg.Proxies) == 0 {
		return Listener{}, fmt.Errorf("at %s requires at least one proxy", bind)
	}

	listener := Listener{Via: cfg.Via, Allow: cfg.Allow, Bind: bind, Proxies: make([]Proxy, 0, len(cfg.Proxies))}
	seen := make(map[string]bool)
	for _, proxy := range cfg.Proxies {
		upstream, err := routeAddress(proxy.Upstream, proxy.Via, false)
		if err != nil {
			return Listener{}, fmt.Errorf("at %s: proxy to: %w", bind, err)
		}
		if len(cfg.Proxies) > 1 && len(proxy.Hosts) == 0 {
			return Listener{}, fmt.Errorf("at %s: an unfiltered proxy must be the only proxy on its listener", bind)
		}
		normalized := Proxy{Via: proxy.Via, Upstream: upstream}
		for _, host := range proxy.Hosts {
			if !validHostname(host) {
				return Listener{}, fmt.Errorf("at %s: invalid proxy host %q", bind, host)
			}
			host = strings.ToLower(host)
			if seen[host] {
				return Listener{}, fmt.Errorf("at %s: duplicate proxy host %q", bind, host)
			}
			seen[host] = true
			normalized.Hosts = append(normalized.Hosts, host)
		}
		listener.Proxies = append(listener.Proxies, normalized)
	}
	return listener, nil
}

// @pure
func parseProxy(node kdly.Node) (Proxy, error) {
	if node.Name != "proxy" {
		return Proxy{}, fmt.Errorf("expected proxy, got %q", node.Name)
	}
	var proxy Proxy
	for _, p := range node.Properties {
		if p.Value.Type != kdly.ValueTypeString || p.Value.Value == "" {
			return Proxy{}, fmt.Errorf("invalid proxy property %q", p.Key)
		}
		switch {
		case p.Key == "to" && proxy.Upstream == "":
			proxy.Upstream = p.Value.Value
		case p.Key == "via" && proxy.Via == "" && validName(p.Value.Value):
			proxy.Via = p.Value.Value
		default:
			return Proxy{}, fmt.Errorf("invalid or duplicate proxy property %q", p.Key)
		}
	}
	if len(node.Arguments) != 0 || proxy.Upstream == "" {
		return Proxy{}, fmt.Errorf("proxy requires one to property")
	}
	for _, filter := range node.Children {
		if filter.Name != "host" {
			return Proxy{}, fmt.Errorf("unknown proxy filter %q", filter.Name)
		}
		if len(filter.Arguments) != 1 || filter.Arguments[0].Type != kdly.ValueTypeString ||
			len(filter.Properties) != 0 || len(filter.Children) != 0 {
			return Proxy{}, fmt.Errorf("host requires exactly one hostname and no properties or children")
		}
		proxy.Hosts = append(proxy.Hosts, filter.Arguments[0].Value)
	}
	return proxy, nil
}

// A nonempty via is assigned only after resolveIroh validates the URI and peers.
// @pure
func routeAddress(address, via string, bind bool) (string, error) {
	if via != "" {
		return address, nil
	}
	return normalizeAddress(address, bind)
}

// @pure
func normalizeAddress(address string, bind bool) (string, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", fmt.Errorf("expected host:port, got %q", address)
	}
	portNum, err := strconv.ParseUint(port, 10, 16)
	if err != nil || portNum == 0 {
		return "", fmt.Errorf("port in %q must be between 1 and 65535", address)
	}

	switch {
	case host == "":
		host = "localhost"
	case host == "*" && bind:
		host = "0.0.0.0"
	default:
		if ip, err := netip.ParseAddr(host); err == nil {
			host = ip.String()
		} else if validHostname(host) {
			host = strings.ToLower(host)
		} else {
			return "", fmt.Errorf("invalid host in %q", address)
		}
	}
	return net.JoinHostPort(host, strconv.FormatUint(portNum, 10)), nil
}

// @pure
func validHostname(host string) bool {
	for label := range strings.SplitSeq(strings.TrimSuffix(host, "."), ".") {
		if label == "" {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}
