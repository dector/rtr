package manifest

import (
	"slices"
	"strings"
	"testing"
)

// @~io
func TestParseProxyHostAliases(t *testing.T) {
	m, err := Parse(`
at :8050 {
    proxy to=:8080 {
        host App.Example.com
        host www.example.com
    }
}
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Listeners) != 1 || len(m.Listeners[0].Proxies) != 1 {
		t.Fatalf("got listeners %+v, want one listener with one proxy", m.Listeners)
	}
	proxy := m.Listeners[0].Proxies[0]
	if want := []string{"app.example.com", "www.example.com"}; !slices.Equal(proxy.Hosts, want) {
		t.Errorf("hosts = %v, want %v", proxy.Hosts, want)
	}
}

// @~io
func TestParseRejectsInvalidHostRoutes(t *testing.T) {
	for _, tt := range []struct {
		name, secondProxy, wantError string
	}{
		{
			name: "duplicate host regardless of case",
			secondProxy: `proxy to=:8081 {
        host APP.EXAMPLE.COM
    }`,
			wantError: `duplicate proxy host "app.example.com"`,
		},
		{
			name:        "mixed filtered and unfiltered proxies",
			secondProxy: `proxy to=:8081`,
			wantError:   "an unfiltered proxy must be the only proxy",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(`
at :8050 {
    proxy to=:8080 {
        host app.example.com
    }
    ` + tt.secondProxy + `
}
`)
			if err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("Parse() error = %v, want it to contain %q", err, tt.wantError)
			}
		})
	}
}
