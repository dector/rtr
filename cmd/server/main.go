package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/urfave/cli/v3"

	"rtr/internal/app"
	"rtr/internal/app/config"
	"rtr/internal/manifest"
)

func main() {
	cmd := &cli.Command{
		Name:  "rtr",
		Usage: "Run the rtr HTTP server",
		Commands: []*cli.Command{
			{
				Name:   "serve",
				Usage:  "Start the HTTP server",
				Action: serve,
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:    "manifest",
						Aliases: []string{"m"},
						Usage:   "Validate a manifest file and exit",
					},
				},
			},
		},
	}
	if err := cmd.Run(context.Background(), os.Args); err != nil {
		log.Fatal(err)
	}
}

func serve(_ context.Context, cmd *cli.Command) error {
	if cmd.IsSet("manifest") {
		return validateManifest(cmd.String("manifest"))
	}

	cfg, err := config.Resolve()
	if err != nil {
		return err
	}

	return runWithSignals(app.New(cfg).Run)
}

// @~io
func validateManifest(path string) error {
	if path == "" {
		return fmt.Errorf("manifest path must not be empty")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	m, err := manifest.Parse(string(data))
	if err != nil {
		return fmt.Errorf("manifest %q: %w", path, err)
	}
	if len(m.Listeners) == 0 {
		log.Printf("warning: manifest has no listeners: %q", path)
	}
	return nil
}
