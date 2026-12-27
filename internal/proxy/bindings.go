package proxy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	gonanoid "github.com/matoous/go-nanoid/v2"

	"rtr/internal/manifest"
	"rtr/internal/tunnel"
)

const uidAlphabet = "23456789abcdefghjkmnpqrstuvwxyz"
const uidLength = 8

type bindingInfo struct {
	UID string `json:"uid"`
	manifest.Listener
}

type liveBinding struct {
	bindingInfo
	boundProxy
}

type bindingManager struct {
	mu       sync.Mutex
	stopped  bool
	live     map[string]liveBinding
	routes   *routeSet
	serveErr chan error
}

// @pure
func newTransport() *http.Transport {
	return &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

// Run serves the configured proxies and optional admin API until canceled or a server fails.
// @io
func Run(ctx context.Context, m manifest.Manifest) (err error) {
	network, err := tunnel.Open(m)
	if err != nil {
		return err
	}
	transport := newTransport()
	routes := &routeSet{base: transport, network: network}
	defer routes.close()
	defer transport.CloseIdleConnections()

	manager := &bindingManager{
		live:     make(map[string]liveBinding),
		routes:   routes,
		serveErr: make(chan error, 1),
	}
	var admin boundProxy
	defer func() {
		servers := manager.stop()
		if admin.listener != nil {
			servers = append(servers, admin)
		}
		err = errors.Join(err, shutdownProxies(servers))
	}()

	for _, cfg := range m.Listeners {
		uid, err := nextUID(manager.live, nil)
		if err != nil {
			return fmt.Errorf("generate binding UID: %w", err)
		}
		proxy, err := routes.bindProxy(ctx, cfg)
		if err != nil {
			return err
		}
		manager.live[uid] = liveBinding{bindingInfo{uid, cfg}, proxy}
	}
	if m.Admin.Enabled {
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(m.Admin.Port))
		listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", address)
		if err != nil {
			return fmt.Errorf("bind admin API on %s: %w", address, err)
		}
		admin = boundProxy{listener: listener, server: &http.Server{
			Handler:     adminHandler(manager, listener.Addr().String()),
			ReadTimeout: 5 * time.Second,
		}}
	}

	for _, binding := range manager.live {
		manager.startBinding(binding)
	}
	if admin.listener != nil {
		log.Printf("unauthenticated admin API listening on %s", admin.listener.Addr())
		manager.serve("admin API", admin)
	}

	select {
	case err = <-manager.serveErr:
	case <-ctx.Done():
	}
	log.Print("shutting down HTTP servers")
	return err
}

// @io
func nextUID(live, staged map[string]liveBinding) (string, error) {
	for {
		uid, err := gonanoid.Generate(uidAlphabet, uidLength)
		if err != nil {
			return "", err
		}
		if _, ok := live[uid]; ok {
			continue
		}
		if _, ok := staged[uid]; !ok {
			return uid, nil
		}
	}
}

// @io
func (m *bindingManager) startBinding(binding liveBinding) {
	for _, route := range binding.Proxies {
		if len(route.Hosts) == 0 {
			log.Printf("proxy listening on %s -> %s", binding.listener.Addr(), route.Upstream)
		} else {
			log.Printf("proxy listening on %s for %s -> %s", binding.listener.Addr(), strings.Join(route.Hosts, ", "), route.Upstream)
		}
	}
	m.serve("proxy", binding.boundProxy)
}

// @io
func (m *bindingManager) serve(name string, server boundProxy) {
	go func() {
		err := server.server.Serve(server.listener)
		if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
			return
		}
		select {
		case m.serveErr <- fmt.Errorf("serve %s on %s: %w", name, server.listener.Addr(), err):
		default:
		}
	}()
}

func (m *bindingManager) stop() []boundProxy {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopped = true
	servers := make([]boundProxy, 0, len(m.live))
	for _, binding := range m.live {
		servers = append(servers, binding.boundProxy)
	}
	return servers
}

func (m *bindingManager) list() []bindingInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	bindings := make([]bindingInfo, 0, len(m.live))
	for _, binding := range m.live {
		if !binding.UsesIroh() {
			bindings = append(bindings, binding.bindingInfo)
		}
	}
	slices.SortFunc(bindings, func(a, b bindingInfo) int { return strings.Compare(a.Bind, b.Bind) })
	return bindings
}

type bindingChange struct {
	add    *manifest.Listener
	remove string
}

// @io
func (m *bindingManager) apply(ctx context.Context, changes []bindingChange) ([]string, *manageError) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return nil, newManageError(http.StatusServiceUnavailable, "server is shutting down")
	}

	occupied := make(map[string]bool, len(m.live))
	for _, binding := range m.live {
		occupied[binding.Bind] = true
	}
	seen := make(map[string]bool)
	for i, change := range changes {
		var bind string
		if change.add != nil {
			bind = change.add.Bind
			if occupied[bind] {
				return nil, newManageError(http.StatusConflict, "bind address already in use: "+bind).at(i)
			}
		} else {
			binding, ok := m.live[change.remove]
			if !ok || binding.UsesIroh() {
				return nil, newManageError(http.StatusNotFound, "binding UID not found").at(i)
			}
			bind = binding.Bind
		}
		if seen[bind] {
			return nil, newManageError(http.StatusConflict, "repeated bind address: "+bind).at(i)
		}
		seen[bind] = true
	}

	staged := make(map[string]liveBinding)
	defer func() {
		for _, binding := range staged {
			_ = binding.listener.Close()
		}
	}()
	uids := make([]string, len(changes))
	for i, change := range changes {
		if change.add == nil {
			uids[i] = change.remove
			continue
		}
		uid, err := nextUID(m.live, staged)
		if err != nil {
			log.Printf("generate binding UID: %v", err)
			return nil, newManageError(http.StatusInternalServerError, "could not generate binding UID").at(i)
		}
		proxy, err := m.routes.bindProxy(ctx, *change.add)
		if err != nil {
			if errors.Is(err, syscall.EADDRINUSE) {
				return nil, newManageError(http.StatusConflict, err.Error()).at(i)
			}
			return nil, newManageError(http.StatusBadRequest, err.Error()).at(i)
		}
		staged[uid] = liveBinding{bindingInfo{uid, *change.add}, proxy}
		uids[i] = uid
	}
	if ctx.Err() != nil {
		return nil, newManageError(http.StatusRequestTimeout, "request canceled")
	}

	// All fallible preparation is done. Update the live set before releasing the lock.
	for _, change := range changes {
		if change.remove != "" {
			binding := m.live[change.remove]
			_ = binding.server.Close()
			// Close the socket even if Serve hasn't registered it yet.
			_ = binding.listener.Close()
			delete(m.live, change.remove)
		}
	}
	for _, uid := range uids {
		if binding, ok := staged[uid]; ok {
			m.live[uid] = binding
			m.startBinding(binding)
			delete(staged, uid)
		}
	}
	return uids, nil
}
