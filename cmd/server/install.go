package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/urfave/cli/v3"
)

const serviceName = "rtr.service"

// @pure
func installCommand() *cli.Command {
	return &cli.Command{
		Name:   "install",
		Usage:  "Install rtr as a service",
		Action: install,
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "systemd", Usage: "Install, enable, and start a systemd user service"},
			&cli.StringFlag{Name: "manifest", Aliases: []string{"m"}, Usage: "Serve HTTP proxies from this manifest"},
			&cli.BoolFlag{Name: "rewrite", Usage: "Replace a different local rtr.service and restart it"},
		},
	}
}

// @io
func install(ctx context.Context, cmd *cli.Command) error {
	if !cmd.Bool("systemd") || cmd.Args().Len() != 0 {
		return fmt.Errorf("usage: rtr install --systemd [--manifest path] [--rewrite]")
	}
	if runtime.GOOS != "linux" {
		return fmt.Errorf("systemd user service installation requires Linux")
	}

	binary, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate rtr executable: %w", err)
	}
	exeDir := filepath.Dir(binary)
	if filepath.Base(exeDir) == "exe" && strings.HasPrefix(filepath.Base(filepath.Dir(filepath.Dir(exeDir))), "go-build") {
		return fmt.Errorf("cannot install from go run; build rtr to a permanent path and run it from there")
	}

	info, err := os.Stat(binary)
	if err != nil {
		return fmt.Errorf("check rtr executable: %w", err)
	}
	if !filepath.IsAbs(binary) || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return fmt.Errorf("rtr executable must be a regular, executable file at an absolute path: %q", binary)
	}

	args := []string{binary, "serve"}
	if cmd.IsSet("manifest") {
		path := cmd.String("manifest")
		if path == "" {
			return fmt.Errorf("manifest path must not be empty")
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return fmt.Errorf("resolve manifest path: %w", err)
		}
		m, err := loadManifest(path)
		if err != nil {
			return err
		}
		if len(m.Listeners) == 0 && !m.Admin.Enabled {
			return fmt.Errorf("manifest %q has no listeners and no enabled admin endpoint", path)
		}
		args = append(args, "--manifest", path)
	}
	unit, err := renderSystemdUnit(args)
	if err != nil {
		return err
	}

	configDir, err := os.UserConfigDir()
	if err != nil {
		return fmt.Errorf("find user config directory: %w", err)
	}
	path := filepath.Join(configDir, "systemd", "user", serviceName)
	if !filepath.IsAbs(path) {
		return fmt.Errorf("systemd user config directory must be absolute: %q", configDir)
	}
	if err := installSystemdUnit(ctx, path, unit, cmd.Bool("rewrite")); err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.Writer, "rtr.service is enabled and running")
	return err
}

// @pure
func renderSystemdUnit(args []string) ([]byte, error) {
	quoted := make([]string, 0, len(args))
	escape := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`)
	for i, arg := range args {
		if !utf8.ValidString(arg) || strings.ContainsFunc(arg, unicode.IsControl) {
			return nil, fmt.Errorf("unsupported character in systemd argument %q", arg)
		}
		// systemd rejects quotes and backslashes in executable paths even when escaped.
		if i == 0 && strings.ContainsAny(arg, `"'\`) {
			return nil, fmt.Errorf("systemd does not support this executable path: %q", arg)
		}
		quoted = append(quoted, `"`+escape.Replace(arg)+`"`)
	}
	// The colon prefix disables systemd's environment variable substitution.
	return []byte("[Unit]\nDescription=rtr HTTP server\n\n[Service]\nType=exec\nExecStart=:" +
		strings.Join(quoted, " ") + "\n\n[Install]\nWantedBy=default.target\n"), nil
}

// @io
func installSystemdUnit(ctx context.Context, path string, unit []byte, rewrite bool) error {
	info, err := os.Lstat(path)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("inspect unit: %w", err)
	}
	if exists && !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to replace non-regular unit %q", path)
	}

	properties, err := systemctl(ctx, "show", "--property=LoadState,FragmentPath,Transient", serviceName)
	if err != nil {
		return fmt.Errorf("cannot query the systemd user manager: %w", err)
	}
	for line := range strings.SplitSeq(properties, "\n") {
		fragment, ok := strings.CutPrefix(line, "FragmentPath=")
		if ok && fragment != "" && fragment != path {
			return fmt.Errorf("%s is managed from %q; refusing to shadow it", serviceName, fragment)
		}
		if line == "Transient=yes" || (!exists && line == "LoadState=masked") {
			return fmt.Errorf("%s is transient or masked; refusing to replace it", serviceName)
		}
	}

	hashPath := filepath.Join(filepath.Dir(path), "."+serviceName+".sha256")
	wanted := unitHash(unit)
	changed := true
	if exists {
		current, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read unit: %w", err)
		}
		currentHash := unitHash(current)
		changed = currentHash != wanted
		if changed && !rewrite {
			return fmt.Errorf("%q differs from the requested unit (%s); use --rewrite to replace it", path, unitOrigin(hashPath, currentHash))
		}
	}
	if changed {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return fmt.Errorf("create user unit directory: %w", err)
		}
		if err := writeUnitFile(path, unit, exists); err != nil {
			return fmt.Errorf("write unit: %w", err)
		}
		if err := writeUnitFile(hashPath, []byte(wanted+"\n"), true); err != nil {
			return fmt.Errorf("unit written, but could not save its hash: %w", err)
		}
	}

	// Enabling also reloads the manager's unit files.
	if _, err := systemctl(ctx, "enable", serviceName); err != nil {
		return err
	}
	fragment, err := systemctl(ctx, "show", "--property=FragmentPath", "--value", serviceName)
	if err != nil {
		return err
	}
	if fragment != path {
		return fmt.Errorf("systemd loaded %s from %q, not %q; refusing to start it", serviceName, fragment, path)
	}

	action := "start"
	if exists && changed {
		action = "restart"
	}
	if _, err := systemctl(ctx, action, serviceName); err != nil {
		return fmt.Errorf("%w; see journalctl --user -u %s", err, serviceName)
	}
	if _, err := systemctl(ctx, "is-active", serviceName); err != nil {
		return fmt.Errorf("%s is not active: %w; see journalctl --user -u %s", serviceName, err, serviceName)
	}
	return nil
}

// @pure
func unitHash(unit []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(unit))
}

// @~io
func unitOrigin(path, currentHash string) string {
	info, err := os.Lstat(path)
	if err == nil && info.Mode().IsRegular() {
		if saved, err := os.ReadFile(path); err == nil {
			if strings.TrimSpace(string(saved)) == currentHash {
				return "unchanged since the last install"
			}
			return "does not match the last installed hash"
		}
	}
	return "no saved installer hash"
}

// @io
func writeUnitFile(path string, contents []byte, replace bool) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".rtr-install-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(contents)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	if replace {
		return os.Rename(file.Name(), path)
	}
	// Don't clobber a unit created since the initial existence check.
	return os.Link(file.Name(), path)
}

// @io
func systemctl(ctx context.Context, args ...string) (string, error) {
	output, err := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	text := strings.TrimSpace(string(output))
	if err != nil {
		if text != "" {
			err = fmt.Errorf("%w: %s", err, text)
		}
		return "", fmt.Errorf("systemctl --user %s: %w", strings.Join(args, " "), err)
	}
	return text, nil
}
