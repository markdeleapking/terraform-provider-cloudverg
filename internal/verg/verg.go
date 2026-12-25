// Package verg runs the verg command of the person or machine that runs Terraform. A change to an app is signed there, with
// that person's operator key. This provider never reads the key and has no signing of its own.
package verg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const maxMessage = 1500

var appLine = regexp.MustCompile(`(?m)^app=([a-z0-9][a-z0-9-]*)\r?$`)

// Run starts verg with arguments, never through a shell. env is added to the environment of the command only.
func Run(ctx context.Context, env []string, args ...string) (string, error) {
	bin, err := exec.LookPath("verg")
	if err != nil {
		return "", errors.New("the verg command is not installed here. An app is signed with your own operator key, and verg does that. Install it: https://console.cloudverg.com/docs/ship-apps")
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		text := strings.TrimSpace(stderr.String())
		if text == "" {
			text = strings.TrimSpace(stdout.String())
		}
		if len(text) > maxMessage {
			text = "..." + text[len(text)-maxMessage:]
		}
		return "", fmt.Errorf("verg %s: %s (%w)", strings.Join(args[:min(2, len(args))], " "), text, err)
	}
	return stdout.String(), nil
}

// WithSpec writes a spec to a private file for as long as fn runs.
func WithSpec(spec string, fn func(file string) error) error {
	dir, err := os.MkdirTemp("", "verg-spec-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "verg.toml")
	if err := os.WriteFile(file, []byte(spec), 0o600); err != nil {
		return err
	}
	return fn(file)
}

// AppName checks a spec file and returns the name of the app in it.
func AppName(ctx context.Context, env []string, file string) (string, error) {
	out, err := Run(ctx, env, "app", "check", file)
	if err != nil {
		return "", err
	}
	m := appLine.FindStringSubmatch(out)
	if m == nil {
		return "", errors.New("verg app check did not name the app in the spec")
	}
	return m[1], nil
}
