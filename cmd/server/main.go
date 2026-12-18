package main

import (
	"context"
	"log"
	"os"

	"github.com/urfave/cli/v3"

	"rtr/internal/app"
	"rtr/internal/app/config"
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
			},
		},
	}
	if err := cmd.Run(context.Background(), os.Args); err != nil {
		log.Fatal(err)
	}
}

func serve(_ context.Context, _ *cli.Command) error {
	cfg, err := config.Resolve()
	if err != nil {
		return err
	}

	return runWithSignals(app.New(cfg).Run)
}
