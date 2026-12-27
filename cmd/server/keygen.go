//go:build iroh && cgo && linux && (amd64 || arm64)

package main

import (
	"context"
	"fmt"
	"os"

	iroh "git.coopcloud.tech/decentral1se/iroh-go"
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
	key := iroh.SecretKeyGenerate()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(key.ToBytes())
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return err
	}
	_, err = fmt.Fprintln(cmd.Root().Writer, key.Public().String())
	return err
}
