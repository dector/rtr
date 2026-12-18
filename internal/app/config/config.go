package config

import "rtr/internal/app"

// Resolve loads the application's startup configuration.
func Resolve() (*app.AppCfg, error) {
	cfg := app.NewWithDefaults()

	// Apply layers from lowest to highest priority.
	for _, apply := range []func(*app.AppCfg) error{
		applyConfigFile,
		applyEnv,
		applyCLIArgs,
	} {
		if err := apply(cfg); err != nil {
			return nil, err
		}
	}

	return cfg, nil
}

func applyConfigFile(_ *app.AppCfg) error {
	return nil
}

func applyCLIArgs(_ *app.AppCfg) error {
	return nil
}
