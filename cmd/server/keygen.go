//go:build iroh && (!cgo || (linux && (amd64 || arm64)))

package main

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"os"

	"github.com/urfave/cli/v3"
)

// @io
func init() {
	optionalCommands = append(optionalCommands, &cli.Command{
		Name:      "keygen",
		Usage:     "Create an Iroh private key and print its public endpoint ID",
		ArgsUsage: "FILE",
		Action:    keygen,
	})
}

// @io
func keygen(_ context.Context, cmd *cli.Command) error {
	if cmd.Args().Len() != 1 {
		return fmt.Errorf("usage: rtr keygen FILE")
	}
	path := cmd.Args().First()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(key.Seed())
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return err
	}
	_, err = fmt.Fprintf(cmd.Root().Writer, "%x\n", pub)
	return err
}
