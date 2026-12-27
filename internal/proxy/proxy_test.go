package proxy

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"rtr/internal/manifest"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

// @~io
func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// @~io
func TestListenerHandlerRoutesByHost(t *testing.T) {
	routes := []manifest.Proxy{
		{Upstream: "app:8080", Hosts: []string{"app.example.com", "www.example.com"}},
		{Upstream: "api:8081", Hosts: []string{"api.example.com"}},
	}
	for _, tt := range []struct {
		host, wantUpstream string
		wantStatus         int
	}{
		{host: "app.example.com", wantUpstream: "app:8080", wantStatus: http.StatusOK},
		{host: "www.example.com", wantUpstream: "app:8080", wantStatus: http.StatusOK},
		{host: "WWW.EXAMPLE.COM:8050", wantUpstream: "app:8080", wantStatus: http.StatusOK},
		{host: "api.example.com", wantUpstream: "api:8081", wantStatus: http.StatusOK},
		{host: "unknown.example.com", wantStatus: http.StatusNotFound},
	} {
		t.Run(tt.host, func(t *testing.T) {
			var upstreams []string
			transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				upstreams = append(upstreams, r.URL.Host)
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			})
			handler := (&routeSet{base: transport}).newListenerHandler(routes)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Host = tt.host
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, req)

			if resp.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", resp.Code, tt.wantStatus)
			}
			if tt.wantUpstream == "" {
				if len(upstreams) != 0 {
					t.Errorf("contacted upstreams %v, want none", upstreams)
				}
			} else if len(upstreams) != 1 || upstreams[0] != tt.wantUpstream {
				t.Errorf("contacted upstreams %v, want only %q", upstreams, tt.wantUpstream)
			}
		})
	}
}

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

// @~io
func TestReverseProxyFixedLengthBodyAfterServerClose(t *testing.T) {
	req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(
		"POST / HTTP/1.1\r\nHost: example.com\r\nContent-Length: 4\r\n\r\ndata")))
	if err != nil {
		t.Fatal(err)
	}
	transport := roundTripFunc(func(out *http.Request) (*http.Response, error) {
		defer out.Body.Close()
		var buf [4]byte
		if _, err := io.ReadFull(out.Body, buf[:]); err != nil || string(buf[:]) != "data" {
			t.Fatalf("forwarded body = %q, err = %v", buf, err)
		}
		// The server can close the body when the response starts, before
		// the transport checks for bytes beyond Content-Length.
		if err := req.Body.Close(); err != nil {
			t.Fatal(err)
		}
		if n, err := out.Body.Read(buf[:]); n != 0 || err != io.EOF {
			t.Errorf("final read = (%d, %v), want (0, EOF)", n, err)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	newReverseProxy("app:8080", transport).ServeHTTP(httptest.NewRecorder(), req)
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

// @io
func TestShutdownProxiesLetsActiveResponseFinish(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	const want = "finished"
	finish := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Send headers so the client knows the response is in flight before shutdown.
		w.(http.Flusher).Flush()
		select {
		case <-finish:
			fmt.Fprint(w, want)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(upstream.Close)
	proxy := httptest.NewServer(newReverseProxy(upstream.Listener.Addr().String(), upstream.Client().Transport))
	t.Cleanup(proxy.Close)
	addr := proxy.Listener.Addr().String()
	stoppedAccepting := make(chan struct{})
	proxy.Config.RegisterOnShutdown(func() { close(stoppedAccepting) })

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, proxy.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := proxy.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	done := make(chan error, 1)
	go func() {
		done <- shutdownProxies([]boundProxy{{listener: proxy.Listener, server: proxy.Config}})
	}()
	select {
	case <-stoppedAccepting:
	case <-ctx.Done():
		t.Fatal("listener did not start shutting down:", ctx.Err())
	}

	if conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr); err == nil {
		conn.Close()
		t.Fatal("listener accepted a new connection during shutdown")
	}
	close(finish)
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != want {
		t.Errorf("response body = %q, want %q", body, want)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("shutdown did not finish:", ctx.Err())
	}
}

// @~io
func TestAdminCannotManageIroh(t *testing.T) {
	cfg := manifest.Listener{Bind: "localhost:8080", Proxies: []manifest.Proxy{{Via: "work", Upstream: "iroh://remote/api"}}}
	manager := bindingManager{live: map[string]liveBinding{"id": {bindingInfo: bindingInfo{UID: "id", Listener: cfg}}}}
	if len(manager.list()) != 0 {
		t.Fatal("manifest-only route in admin list")
	}
	if _, err := manager.apply(t.Context(), []bindingChange{{remove: "id"}}); err == nil || err.Status != http.StatusNotFound {
		t.Fatalf("remove: %v", err)
	}
	op := manageOperation{Op: "add", Bind: cfg.Bind, Proxies: []manifest.Proxy{{Upstream: "iroh://remote/api"}}}
	if _, err := op.change(); err == nil {
		t.Fatal("admin accepted iroh destination")
	}
}
