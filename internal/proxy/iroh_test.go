//go:build iroh && (!cgo || (linux && (amd64 || arm64)))

package proxy

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rtr/internal/manifest"
	"rtr/internal/tunnel"
)

// @io
func testKey(t *testing.T) (path, id string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, key.Seed(), 0600); err != nil {
		t.Fatal(err)
	}
	return path, fmt.Sprintf("%x", pub)
}

// @io
func TestIrohDuplicateKey(t *testing.T) {
	path, _ := testKey(t)
	cfg := manifest.Identity{KeyFile: path}
	if n, err := tunnel.Open(manifest.Manifest{Identities: map[string]manifest.Identity{"a": cfg, "b": cfg}}); err == nil {
		n.Close()
		t.Fatal("accepted duplicate private key")
	}
}

// Exercise real private endpoints with the same destination selected through
// different identities. Only the authenticated laptop endpoint is allowed.
// @io
func TestIrohHTTPAuthorization(t *testing.T) {
	testIrohHTTPAuthorization(t, "")
}

// @io
func TestIrohInterop(t *testing.T) {
	binary := os.Getenv("RTR_IROH_PROVIDER")
	if binary == "" {
		t.Skip("set RTR_IROH_PROVIDER to an rtr binary built with the other backend")
	}
	testIrohHTTPAuthorization(t, binary)
}

// @io
func startIrohProvider(t *testing.T, binary, config string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "provider.kdl")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	cmd := exec.CommandContext(ctx, binary, "serve", "-m", path)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); cmd.Wait() })
	logs := bufio.NewScanner(stderr)
	for logs.Scan() {
		t.Log(logs.Text())
		if strings.Contains(logs.Text(), "proxy listening on server:iroh://api") {
			return
		}
	}
	t.Fatal("provider exited before listening")
}

// @io
func testIrohHTTPAuthorization(t *testing.T, binary string) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Host != "allowed.localhost" || r.URL.RequestURI() != "/path?a=b" {
			t.Errorf("unexpected request %s %s", r.Host, r.URL)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		w.Write(body)
	}))
	defer backend.Close()
	sock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatal(err)
	}
	port := sock.LocalAddr().(*net.UDPAddr).Port
	sock.Close()
	serverPath, serverID := testKey(t)
	clientPath, clientID := testKey(t)
	otherPath, otherID := testKey(t)
	providerConfig := fmt.Sprintf(`iroh server port=%d {
 key-file %q
 peer laptop %q
 peer other %q
}
at "iroh://api" via=server {
 allow laptop
 proxy to=%q
}
`, port, serverPath, clientID, otherID, backend.Listener.Addr().String())
	if binary != "" {
		startIrohProvider(t, binary, providerConfig)
		providerConfig = ""
	}
	m, err := manifest.Parse(providerConfig + fmt.Sprintf(`iroh laptop {
 key-file %q
 peer home %q { address "127.0.0.1:%d"; }
}
iroh other {
 key-file %q
 peer home %q { address "127.0.0.1:%d"; }
}
at :8080 {
 proxy to="iroh://home/api" via=laptop { host allowed.localhost; }
 proxy to="iroh://home/api" via=other { host denied.localhost; }
}`, clientPath, serverID, port, otherPath, serverID, port))
	if err != nil {
		t.Fatal(err)
	}
	n, err := tunnel.Open(m)
	if err != nil {
		t.Fatal(err)
	}
	transport := newTransport()
	defer transport.CloseIdleConnections()
	routes := routeSet{base: transport, network: n}
	defer routes.close()
	if binary == "" {
		provider, err := routes.bindProxy(t.Context(), m.Listeners[0])
		if err != nil {
			t.Fatal(err)
		}
		defer provider.server.Close()
		go provider.server.Serve(provider.listener)
	}
	consumer := httptest.NewServer(routes.newListenerHandler(m.Listeners[len(m.Listeners)-1].Proxies))
	defer consumer.Close()
	client := consumer.Client()
	client.Timeout = 8 * time.Second
	payload := strings.Repeat("abcdefgh", 16384)
	for i, host := range []string{"allowed.localhost", "denied.localhost", "allowed.localhost"} {
		req, err := http.NewRequest("POST", consumer.URL+"/path?a=b", strings.NewReader(payload))
		if err != nil {
			t.Fatalf("%d %s: %v", i, host, err)
		}
		req.Host = host
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%d %s: %v", i, host, err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("%d %s: %v", i, host, err)
		}
		if host == "denied.localhost" {
			if resp.StatusCode != 502 {
				t.Fatalf("denied status %d", resp.StatusCode)
			}
		} else if resp.StatusCode != 200 || string(data) != payload {
			t.Fatalf("allowed status %d, received %d bytes", resp.StatusCode, len(data))
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("backend calls: %d", calls.Load())
	}
}
