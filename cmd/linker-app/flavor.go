package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenhg5/linker/internal/autostart"
	"github.com/chenhg5/linker/internal/daemon"
)

// flavor is "" for the official app and "preview" for test builds
// (make preview-app sets it with -ldflags "-X main.flavor=preview").
// A preview keeps its own data, port, CLI link and login item, so testing
// it never touches the official Linker.
var flavor string

// previewHome is a build-time override for isolated native acceptance. It is
// ignored by production builds and cannot name a user's configuration folder.
var previewHome string

func isPreview() bool { return flavor == "preview" }

func appName() string {
	if isPreview() {
		return "Linker Preview"
	}
	return "Linker"
}

// appHome honors LINKER_HOME in ordinary builds. An explicitly isolated
// acceptance build pins its private directory before inherited environment.
func appHome() (string, error) {
	if isPreview() && previewHome != "" {
		tmp, err := filepath.EvalSymlinks(os.TempDir())
		if err != nil {
			return "", err
		}
		home, err := filepath.EvalSymlinks(previewHome)
		if err != nil {
			return "", err
		}
		if filepath.Dir(home) != tmp || !strings.HasPrefix(filepath.Base(home), "linker-exit-acceptance-") {
			return "", fmt.Errorf("invalid isolated Preview home")
		}
		return home, nil
	}
	if h := os.Getenv("LINKER_HOME"); h != "" || !isPreview() {
		return daemon.DefaultHome()
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "linker-preview"), nil
}

// apiAddr is the loopback address for the CLI and agents.
func apiAddr() string {
	if a := os.Getenv("LINKER_API_ADDR"); a != "" {
		return a
	}
	return defaultAPIAddr()
}

// defaultAPIAddr is the flavour's usual API address. When it is taken by
// another program, the daemon moves to a free port (daemon.RunOptions
// FallbackPort); an address set in LINKER_API_ADDR is used as given.
func defaultAPIAddr() string {
	if isPreview() {
		return "127.0.0.1:9098"
	}
	return "127.0.0.1:9097"
}

// cliLinkName is the command linked into ~/.local/bin.
func cliLinkName() string {
	if isPreview() {
		return "linker-preview"
	}
	return "linker"
}

func init() {
	if isPreview() {
		autostart.Label = "dev.linker.app.preview"
	}
}
