package app

import "time"

const (
	defaultPort     = 8080
	shutdownTimeout = 30 * time.Second
)

// NewWithDefaults returns the default startup settings.
func NewWithDefaults() *AppCfg {
	return &AppCfg{Port: defaultPort}
}
