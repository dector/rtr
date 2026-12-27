package manifest

import (
	"strings"
	"testing"
)

const directIdentity = `iroh work port=7777 {
 key-file "work.key"
 peer remote "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
  address "127.0.0.1:7778"
 }
}
`

// @~io
func TestIrohRoutes(t *testing.T) {
	m, err := Parse(`at :8080 {
 proxy to="iroh://remote/api" via=work { host work.localhost; }
 proxy via=personal to="iroh://remote/api" { host home.localhost; }
 proxy to=:8090 { host dev.localhost; }
}
at "iroh://api" via=work { allow remote; proxy to=:8090; }
at "iroh://api" via=personal { allow remote; proxy to=:8091; }
iroh personal public=#true {
 key-file "home.key"
 peer remote "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
}
` + directIdentity)
	if err != nil {
		t.Fatal(err)
	}
	if m.Identities["work"].Public || m.Identities["work"].Port != 7777 || !m.Identities["personal"].Public {
		t.Fatalf("identities: %+v", m.Identities)
	}
	for i, want := range []string{"work", "personal", ""} {
		if got := m.Listeners[0].Proxies[i].Via; got != want {
			t.Errorf("proxy %d via %q, want %q", i, got, want)
		}
	}
	m, err = Parse(directIdentity + `at :8080 { proxy to="iroh://remote/api"; }`)
	if err != nil || m.Listeners[0].Proxies[0].Via != "work" {
		t.Fatalf("single identity: %+v %v", m, err)
	}
}

// @~io
func TestInvalidIrohRoutes(t *testing.T) {
	dial := `at :8080 { proxy to="iroh://remote/api"; }`
	for name, input := range map[string]string{
		"no discovery": strings.Replace(directIdentity, `address "127.0.0.1:7778"`, "", 1) + dial,
		"duplicate":    directIdentity + directIdentity,
		"ambiguous": directIdentity + `iroh other { key-file "other.key"; }
` + dial,
		"no allow":         directIdentity + `at "iroh://api" { proxy to=:8090; }`,
		"unknown allow":    directIdentity + `at "iroh://api" { allow other; proxy to=:8090; }`,
		"unknown identity": directIdentity + `at :8080 { proxy to="iroh://remote/api" via=oops; }`,
		"unknown peer":     directIdentity + `at :8080 { proxy to="iroh://missing/api"; }`,
		"bad destination":  directIdentity + `at :8080 { proxy to="iroh://remote/api/foo"; }`,
		"via on tcp":       directIdentity + `at :8080 { proxy to=:8090 via=work; }`,
		"allow on tcp":     directIdentity + `at :8080 { allow remote; proxy to=:8090; }`,
		"invalid port":     strings.Replace(directIdentity, "7777", "65536", 1),
		"duplicate public": strings.Replace(directIdentity, "port=7777", "public=#false public=#true", 1),
		"address":          strings.Replace(directIdentity, "127.0.0.1", "example.org", 1),
		"endpoint ID":      strings.Replace(directIdentity, "0123", "zzzz", 1),
	} {
		if _, err := Parse(input); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}
