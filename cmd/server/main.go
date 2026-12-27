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
	"rtr/internal/proxy"
)

var optionalCommands []*cli.Command

// Release builds set version through the Go linker.
var version = "dev"

// @io
func printVersion(cmd *cli.Command) {
	_, _ = fmt.Fprintln(cmd.Root().Writer, cmd.Root().Version)
}

// @io
func main() {
	cli.VersionPrinter = printVersion
	cmd := &cli.Command{
		Name:    "rtr",
		Usage:   "Run the rtr HTTP server",
		Version: version,
		Commands: []*cli.Command{
			installCommand(),
			{
				Name:   "serve",
				Usage:  "Start the HTTP server",
				Action: serve,
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:    "manifest",
						Aliases: []string{"m"},
						Usage:   "Serve HTTP proxies from a manifest file",
					},
				},
			},
		},
	}
	cmd.Commands = append(cmd.Commands, optionalCommands...)
	if err := cmd.Run(context.Background(), os.Args); err != nil {
		log.Fatal(err)
	}
}

func serve(_ context.Context, cmd *cli.Command) error {
	if cmd.IsSet("manifest") {
		path := cmd.String("manifest")
		m, err := loadManifest(path)
		if err != nil {
			return err
		}
		if len(m.Listeners) == 0 && !m.Admin.Enabled {
			log.Printf("warning: manifest has no listeners: %q", path)
			return nil
		}
		return runWithSignals(func(ctx context.Context) error {
			return proxy.Run(ctx, m)
		})
	}

	cfg, err := config.Resolve()
	if err != nil {
		return err
	}

	return runWithSignals(app.New(cfg).Run)
}

// @~io
func loadManifest(path string) (manifest.Manifest, error) {
	if path == "" {
		return manifest.Manifest{}, fmt.Errorf("manifest path must not be empty")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return manifest.Manifest{}, fmt.Errorf("read manifest: %w", err)
	}
	m, err := manifest.Parse(string(data))
	if err != nil {
		return manifest.Manifest{}, fmt.Errorf("manifest %q: %w", path, err)
	}
	return m, nil
}
