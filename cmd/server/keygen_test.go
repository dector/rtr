//go:build iroh && (!cgo || (linux && (amd64 || arm64)))

package main

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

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
	if info.Size() != ed25519.SeedSize || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("unexpected key file: %v", info)
	}
	if err := run(); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected no overwrite, got %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pub := ed25519.NewKeyFromSeed(data).Public()
	if output.String() != fmt.Sprintf("%x\n", pub) {
		t.Fatal("expected only the endpoint ID")
	}
}
