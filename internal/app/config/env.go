package config

import (
	"fmt"
	"os"
	"strconv"

	"rtr/internal/app"
)

const envPort = "PORT"

func applyEnv(cfg *app.AppCfg) error {
	if value := os.Getenv(envPort); value != "" {
		port, err := strconv.Atoi(value)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("invalid %s %q: expected an integer from 1 to 65535", envPort, value)
		}
		cfg.Port = port
	}

	return nil
}
