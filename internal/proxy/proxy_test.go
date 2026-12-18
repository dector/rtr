package proxy

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// @io
func TestReverseProxyForwardsOriginalRequest(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s\n%s", r.Host, r.RequestURI)
	}))
	t.Cleanup(upstream.Close)
	proxy := httptest.NewServer(newReverseProxy(upstream.Listener.Addr().String(), upstream.Client().Transport))
	t.Cleanup(proxy.Close)

	const host = "public.example:8080"
	const requestURI = "/files/a%2Fb?tag=one&tag=two&name=a+b"
	req, err := http.NewRequest(http.MethodGet, proxy.URL+requestURI, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host

	client := proxy.Client()
	client.Timeout = 5 * time.Second
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if want := host + "\n" + requestURI; string(body) != want {
		t.Errorf("upstream received %q, want %q", body, want)
	}
}

// @io
func TestReverseProxyReturnsBadGatewayWhenUpstreamIsDown(t *testing.T) {
	upstream := httptest.NewServer(http.NotFoundHandler())
	proxy := httptest.NewServer(newReverseProxy(upstream.Listener.Addr().String(), upstream.Client().Transport))
	t.Cleanup(proxy.Close)
	upstream.Close()

	client := proxy.Client()
	client.Timeout = 5 * time.Second
	resp, err := client.Get(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadGateway)
	}
}

// @io
func TestReverseProxyReturnsGatewayTimeoutWhenUpstreamStalls(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// Withhold response headers until the proxy cancels its request.
		<-r.Context().Done()
	}))
	t.Cleanup(upstream.Close)

	transport := &http.Transport{ResponseHeaderTimeout: 100 * time.Millisecond}
	t.Cleanup(transport.CloseIdleConnections)
	proxy := httptest.NewServer(newReverseProxy(upstream.Listener.Addr().String(), transport))
	t.Cleanup(proxy.Close)

	client := proxy.Client()
	client.Timeout = 5 * time.Second
	resp, err := client.Get(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusGatewayTimeout {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusGatewayTimeout)
	}
}
