// Command linker is the Linker CLI and daemon (`linker daemon run`).
package main

import (
	"os"

	"github.com/chenhg5/linker/internal/cli"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/singbox"
	_ "github.com/chenhg5/linker/internal/core/singbox/srsread" // reads .srs copies for route explain
)

func main() {
	if explainDoubleClick(os.Args[1:]) {
		return
	}
	cli.NewCore = func() core.Core { return singbox.New() }
	os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
