package proxy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"rtr/internal/manifest"
)

const shutdownTimeout = 30 * time.Second

type boundProxy struct {
	listener net.Listener
	server   *http.Server
}

// Run serves the manifest's HTTP proxies until ctx is canceled or a listener fails.
// @io
func Run(ctx context.Context, m manifest.Manifest) error {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	defer transport.CloseIdleConnections()

	proxies := make([]boundProxy, 0, len(m.Listeners))
	for _, cfg := range m.Listeners {
		network := "tcp"
		if strings.HasPrefix(cfg.Bind, "0.0.0.0:") {
			// Go may otherwise use an IPv6 dual-stack socket for an IPv4 wildcard.
			network = "tcp4"
		}
		listener, err := (&net.ListenConfig{}).Listen(ctx, network, cfg.Bind)
		if err != nil {
			return fmt.Errorf("bind proxy on %s: %w", cfg.Bind, err)
		}
		defer listener.Close()
		proxies = append(proxies, boundProxy{listener: listener, server: &http.Server{
			Handler:           newListenerHandler(cfg.Proxies, transport),
			ReadHeaderTimeout: 5 * time.Second,
		}})
	}

	serveErr := make(chan error, len(proxies))
	for i, proxy := range proxies {
		for _, route := range m.Listeners[i].Proxies {
			if len(route.Hosts) == 0 {
				log.Printf("proxy listening on %s -> %s", proxy.listener.Addr(), route.Upstream)
			} else {
				log.Printf("proxy listening on %s for %s -> %s", proxy.listener.Addr(), strings.Join(route.Hosts, ", "), route.Upstream)
			}
		}
		go func() {
			serveErr <- fmt.Errorf("serve proxy on %s: %w", proxy.listener.Addr(), proxy.server.Serve(proxy.listener))
		}()
	}

	var err error
	select {
	case err = <-serveErr:
	case <-ctx.Done():
	}
	log.Print("shutting down HTTP proxies")
	return errors.Join(err, shutdownProxies(proxies))
}

// @pure
func newListenerHandler(proxies []manifest.Proxy, transport http.RoundTripper) http.Handler {
	if len(proxies) == 1 && len(proxies[0].Hosts) == 0 {
		return newReverseProxy(proxies[0].Upstream, transport)
	}

	byHost := make(map[string]*httputil.ReverseProxy)
	for _, cfg := range proxies {
		proxy := newReverseProxy(cfg.Upstream, transport)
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
	return &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = r.In.Host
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
			if err := proxy.server.Shutdown(ctx); err != nil {
				_ = proxy.server.Close()
				results <- fmt.Errorf("shut down proxy on %s: %w", proxy.listener.Addr(), err)
				return
			}
			results <- nil
		}()
	}
	var err error
	for range proxies {
		err = errors.Join(err, <-results)
	}
	return err
}
