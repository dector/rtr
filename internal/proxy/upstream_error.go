package proxy

import (
	"errors"
	"net"
	"net/http"
	"syscall"
)

// @pure
func classifyUpstreamError(err error) (status int, reason, hint string) {
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return http.StatusGatewayTimeout, "connect_timeout", "Check network reachability and firewall rules for the upstream."
		}
		// net/http reports this timeout without an exported type or sentinel.
		if timeout.Error() == "net/http: timeout awaiting response headers" {
			return http.StatusGatewayTimeout, "response_header_timeout", "Check whether the upstream is overloaded or slow to send response headers."
		}
		return http.StatusGatewayTimeout, "upstream_timeout", "Check upstream reachability and response times."
	}

	if errors.Is(err, syscall.ECONNREFUSED) {
		return http.StatusBadGateway, "connection_refused", "Check that the upstream is running and listening on the configured port."
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return http.StatusBadGateway, "dns_lookup_failed", "Check the configured upstream hostname, DNS settings, or container service name."
	}
	return http.StatusBadGateway, "upstream_failure", "Check the upstream's logs for errors."
}
