package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"rtr/internal/manifest"
	"rtr/internal/tunnel"
)

const shutdownTimeout = 30 * time.Second

type boundProxy struct {
	listener net.Listener
	server   *http.Server
}

type routeSet struct {
	base    http.RoundTripper
	network tunnel.Network
	tunnels []*http.Transport
}

// @io
func (r *routeSet) proxy(p manifest.Proxy) *httputil.ReverseProxy {
	if p.Via == "" {
		return newReverseProxy(p.Upstream, r.base)
	}
	// Keep connection pools isolated even for identical destinations on different identities.
	t := newTransport()
	t.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) { return r.network.Dial(ctx, p) }
	r.tunnels = append(r.tunnels, t)
	return newReverseProxy(p.Upstream, t)
}

// @io
func (r *routeSet) close() {
	for _, t := range r.tunnels {
		t.CloseIdleConnections()
	}
	if r.network != nil {
		r.network.Close()
	}
}

// @io
func (r *routeSet) bindProxy(ctx context.Context, cfg manifest.Listener) (boundProxy, error) {
	var listener net.Listener
	if cfg.Via != "" {
		listener = r.network.Listener(cfg.Via, cfg.Bind)
	} else {
		network := "tcp"
		if strings.HasPrefix(cfg.Bind, "0.0.0.0:") {
			network = "tcp4"
		}
		var err error
		listener, err = (&net.ListenConfig{}).Listen(ctx, network, cfg.Bind)
		if err != nil {
			return boundProxy{}, fmt.Errorf("bind proxy on %s: %w", cfg.Bind, err)
		}
	}
	return boundProxy{listener: listener, server: &http.Server{
		Handler:           r.newListenerHandler(cfg.Proxies),
		ReadHeaderTimeout: 5 * time.Second,
	}}, nil
}

// @io
func (r *routeSet) newListenerHandler(proxies []manifest.Proxy) http.Handler {
	if len(proxies) == 1 && len(proxies[0].Hosts) == 0 {
		return r.proxy(proxies[0])
	}

	byHost := make(map[string]*httputil.ReverseProxy)
	for _, cfg := range proxies {
		proxy := r.proxy(cfg)
		for _, host := range cfg.Hosts {
			byHost[host] = proxy
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if name, _, err := net.SplitHostPort(host); err == nil {
			host = name
		}
		if proxy := byHost[strings.ToLower(host)]; proxy != nil {
			proxy.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})
}

// @pure
func newReverseProxy(upstream string, transport http.RoundTripper) *httputil.ReverseProxy {
	target := &url.URL{Scheme: "http", Host: upstream}
	if strings.HasPrefix(upstream, manifest.IrohPrefix) {
		target.Host = "iroh.invalid"
	}
	return &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = r.In.Host
			// The server may close the body before the transport's final
			// Content-Length check. Return EOF without reading it again.
			if body := r.Out.Body; body != nil && r.Out.ContentLength > 0 {
				r.Out.Body = struct {
					io.Reader
					io.Closer
				}{io.LimitReader(body, r.Out.ContentLength), body}
			}
			// The proxy does not inspect query parameters; let the upstream parse them.
			r.Out.URL.RawQuery = r.In.URL.RawQuery
			for name := range r.Out.Header {
				if strings.HasPrefix(strings.ToLower(name), "x-forwarded-") {
					delete(r.Out.Header, name)
				}
			}
			r.SetXForwarded()
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			status, reason, hint := classifyUpstreamError(err)
			if r.Context().Err() == nil && !errors.Is(err, context.Canceled) {
				log.Printf("proxy upstream error: upstream=%q status=%d reason=%s hint=%q", upstream, status, reason, hint)
			}
			http.Error(w, http.StatusText(status), status)
		},
	}
}

// @io
func shutdownProxies(proxies []boundProxy) error {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	results := make(chan error, len(proxies))
	for _, proxy := range proxies {
		go func() {
			err := proxy.server.Shutdown(ctx)
			if err != nil {
				_ = proxy.server.Close()
				err = fmt.Errorf("shut down HTTP server on %s: %w", proxy.listener.Addr(), err)
			}
			// Also close sockets whose server never reached Serve.
			_ = proxy.listener.Close()
			results <- err
		}()
	}
	var err error
	for range proxies {
		err = errors.Join(err, <-results)
	}
	return err
}
