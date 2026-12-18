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
	Listeners []Listener
}

// Listener serves one or more proxies on a normalized bind address.
type Listener struct {
	Bind    string
	Proxies []Proxy
}

// Proxy forwards to an HTTP upstream, optionally filtering by hostname.
type Proxy struct {
	Upstream string
	Hosts    []string
}

// Parse reads and validates a KDL manifest without opening listeners or resolving DNS.
// @pure
func Parse(input string) (Manifest, error) {
	doc, err := kdly.NewParser().WithAllowDuplicateProperties().WithNoTypeAnnotations().WithNoComments().Parse(input)
	if err != nil {
		return Manifest{}, fmt.Errorf("parse manifest: %w", err)
	}

	var m Manifest
	seen := make(map[string]bool)
	for i, node := range doc.Nodes {
		listener, err := parseListener(node)
		if err != nil {
			return Manifest{}, fmt.Errorf("manifest node %d: %w", i+1, err)
		}
		if seen[listener.Bind] {
			return Manifest{}, fmt.Errorf("manifest node %d: duplicate bind address %q", i+1, listener.Bind)
		}
		seen[listener.Bind] = true
		m.Listeners = append(m.Listeners, listener)
	}
	return m, nil
}

// @pure
func parseListener(node kdly.Node) (Listener, error) {
	if node.Name != "at" {
		return Listener{}, fmt.Errorf("expected at block, got %q", node.Name)
	}
	if len(node.Arguments) != 1 || node.Arguments[0].Type != kdly.ValueTypeString || len(node.Properties) != 0 {
		return Listener{}, fmt.Errorf("at requires one bind address and no properties")
	}
	bind, err := normalizeAddress(node.Arguments[0].Value, true)
	if err != nil {
		return Listener{}, fmt.Errorf("at: %w", err)
	}
	if len(node.Children) == 0 {
		return Listener{}, fmt.Errorf("at %s requires at least one proxy", bind)
	}

	listener := Listener{Bind: bind}
	seen := make(map[string]bool)
	for _, child := range node.Children {
		proxy, err := parseProxy(child)
		if err != nil {
			return Listener{}, fmt.Errorf("at %s: %w", bind, err)
		}
		if len(node.Children) > 1 && len(proxy.Hosts) == 0 {
			return Listener{}, fmt.Errorf("at %s: an unfiltered proxy must be the only proxy on its listener", bind)
		}
		for _, host := range proxy.Hosts {
			if seen[host] {
				return Listener{}, fmt.Errorf("at %s: duplicate proxy host %q", bind, host)
			}
			seen[host] = true
		}
		listener.Proxies = append(listener.Proxies, proxy)
	}
	return listener, nil
}

// @pure
func parseProxy(node kdly.Node) (Proxy, error) {
	if node.Name != "proxy" {
		return Proxy{}, fmt.Errorf("expected proxy, got %q", node.Name)
	}
	if len(node.Arguments) != 0 || len(node.Properties) != 1 ||
		node.Properties[0].Key != "to" || node.Properties[0].Value.Type != kdly.ValueTypeString {
		return Proxy{}, fmt.Errorf("proxy requires only one to=host:port property")
	}
	upstream, err := normalizeAddress(node.Properties[0].Value.Value, false)
	if err != nil {
		return Proxy{}, fmt.Errorf("proxy to: %w", err)
	}

	proxy := Proxy{Upstream: upstream}
	for _, filter := range node.Children {
		if filter.Name != "host" {
			return Proxy{}, fmt.Errorf("unknown proxy filter %q", filter.Name)
		}
		if len(filter.Arguments) != 1 || filter.Arguments[0].Type != kdly.ValueTypeString ||
			len(filter.Properties) != 0 || len(filter.Children) != 0 {
			return Proxy{}, fmt.Errorf("host requires exactly one hostname and no properties or children")
		}
		host := filter.Arguments[0].Value
		if !validHostname(host) {
			return Proxy{}, fmt.Errorf("invalid proxy host %q", host)
		}
		proxy.Hosts = append(proxy.Hosts, strings.ToLower(host))
	}
	return proxy, nil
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
