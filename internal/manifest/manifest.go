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

// Listener maps a normalized bind address to one HTTP upstream address.
type Listener struct {
	Bind     string
	Upstream string
}

// Parse reads and validates a KDL manifest without opening listeners or resolving DNS.
// @pure
func Parse(input string) (Manifest, error) {
	doc, err := kdly.NewParser().WithAllowDuplicateProperties().WithNoTypeAnnotations().WithNoComments().Parse(input)
	if err != nil {
		return Manifest{}, fmt.Errorf("parse manifest: %w", err)
	}
	if len(doc.Nodes) == 0 {
		return Manifest{}, fmt.Errorf("manifest must contain at least one at block")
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
	if len(node.Children) != 1 || node.Children[0].Name != "proxy" {
		return Listener{}, fmt.Errorf("at %s requires exactly one proxy", bind)
	}
	proxy := node.Children[0]
	if len(proxy.Arguments) != 0 || len(proxy.Children) != 0 || len(proxy.Properties) != 1 ||
		proxy.Properties[0].Key != "to" || proxy.Properties[0].Value.Type != kdly.ValueTypeString {
		return Listener{}, fmt.Errorf("at %s: proxy requires only one to=host:port property", bind)
	}
	upstream, err := normalizeAddress(proxy.Properties[0].Value.Value, false)
	if err != nil {
		return Listener{}, fmt.Errorf("at %s: proxy to: %w", bind, err)
	}
	return Listener{Bind: bind, Upstream: upstream}, nil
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
