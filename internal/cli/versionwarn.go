package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/chenhg5/linker/internal/client"
	"github.com/chenhg5/linker/internal/update"
	"github.com/chenhg5/linker/internal/version"
)

// cliBehindPatches: within one minor version, how many patch releases
// behind Linker the linker command may be before it says so.
const cliBehindPatches = 5

// muchOlder reports whether the linker command (cli) is a much older
// release than the daemon: an older major or minor version, or
// cliBehindPatches patch releases or more. Such a command silently drops
// what it does not know of newer answers (#315: a v0.3.30 command left
// out the cause of failed service checks). Development builds never are.
func muchOlder(cli, daemon string) bool {
	c, ok1 := update.Parse(cli)
	d, ok2 := update.Parse(daemon)
	if !ok1 || !ok2 {
		return false
	}
	if d[0] != c[0] || d[1] != c[1] {
		return d[0] > c[0] || d[0] == c[0] && d[1] > c[1]
	}
	return d[2]-c[2] >= cliBehindPatches
}

// warnOldCLI says once, on stderr, that this command is much older than
// the Linker it talked to: a JSON line with --json, else a line of text.
// Standard output is left as it is.
func warnOldCLI(w io.Writer, jsonOut bool, c *client.Client) {
	if c == nil {
		return
	}
	d := c.DaemonVersion()
	if !muchOlder(version.Version, d) {
		return
	}
	msg := fmt.Sprintf("this linker command is %s and Linker is %s: it may leave out what newer versions report", version.Version, d)
	hint := fmt.Sprintf("update the command to %s (the linker_<version>_<os>_<arch> archive of the release)", d)
	if jsonOut {
		b, _ := json.Marshal(map[string]string{"warning": "cli_outdated", "message": msg, "suggestion": hint})
		fmt.Fprintln(w, string(b))
		return
	}
	fmt.Fprintf(w, "warning: %s\nhint: %s\n", msg, hint)
}
