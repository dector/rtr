//go:build iroh && !cgo

package tunnel

import (
	"slices"
	"testing"

	"github.com/tmc/go-iroh/dns"
	"github.com/tmc/go-iroh/netaddr"
)

func TestPublishRelayChanges(t *testing.T) {
	first, err := netaddr.ParseRelayURL("https://first.example.test")
	if err != nil {
		t.Fatal(err)
	}
	second, err := netaddr.ParseRelayURL("https://second.example.test")
	if err != nil {
		t.Fatal(err)
	}
	var empty netaddr.RelayURL
	var got []string
	publishRelayChanges(slices.Values([]netaddr.RelayURL{empty, first, first, empty, first, second, first}), func(data dns.EndpointData) {
		addrs := data.Addrs()
		if len(addrs) != 1 {
			t.Fatalf("expected one relay address, got %v", addrs)
		}
		relay, ok := addrs[0].(netaddr.RelayAddr)
		if !ok {
			t.Fatalf("expected a relay address, got %T", addrs[0])
		}
		got = append(got, relay.URL.String())
	})
	want := []string{first.String(), second.String(), first.String()}
	if !slices.Equal(got, want) {
		t.Fatalf("published %v, want %v", got, want)
	}
}
