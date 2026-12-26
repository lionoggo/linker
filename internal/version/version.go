// Package version holds the Linker version, set at build time with
// -ldflags "-X github.com/chenhg5/linker/internal/version.Version=v0.1.0".
package version

// Version is the Linker version.
var Version = "dev"

// NoSelfUpdate says why this build neither looks for releases nor installs
// them (daemon.Config.NoUpdates; the app and the daemon show it).
const NoSelfUpdate = "this is a customized build; official releases would replace it"
