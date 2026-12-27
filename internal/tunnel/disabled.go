//go:build !iroh || (cgo && (!linux || (!amd64 && !arm64)))

package tunnel

import (
	"errors"

	"rtr/internal/manifest"
)

// @pure
func Open(m manifest.Manifest) (Network, error) {
	if len(m.Identities) > 0 {
		return nil, errors.New("iroh requires -tags iroh with CGO_ENABLED=0 (pure Go) or CGO_ENABLED=1 (Linux amd64/arm64 only)")
	}
	return nil, nil
}
