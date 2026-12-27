//go:build !iroh || !cgo || !linux || (!amd64 && !arm64)

package tunnel

import (
	"errors"

	"rtr/internal/manifest"
)

// @pure
func Open(m manifest.Manifest) (Network, error) {
	if len(m.Identities) > 0 {
		return nil, errors.New("iroh requires a Linux amd64/arm64 build with CGO_ENABLED=1 and -tags iroh")
	}
	return nil, nil
}
