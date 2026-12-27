//go:build iroh && cgo && linux && (amd64 || arm64)

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	iroh "git.coopcloud.tech/decentral1se/iroh-go"
	"github.com/urfave/cli/v3"
)

// @io
func TestKeygen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "personal.key")
	var output bytes.Buffer
	run := func() error {
		cmd := cli.Command{Name: "rtr", Commands: optionalCommands, Writer: &output}
		return cmd.Run(t.Context(), []string{"rtr", "keygen", path})
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 || info.Size() != 32 {
		t.Fatalf("unexpected key file: %v", info)
	}
	if err := run(); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected no overwrite, got %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	key, err := iroh.SecretKeyFromBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if output.String() != key.Public().String()+"\n" {
		t.Fatal("expected only the endpoint ID")
	}
}
