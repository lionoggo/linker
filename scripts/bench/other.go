//go:build !linux

// Command bench measures Linker's proxy core against other cores. The
// measuring runs only on Linux (network namespaces); here it writes the
// benchmark's profile for a real server, for measuring the desktop apps by
// hand. See docs/benchmark.md.
package main

import (
	"fmt"
	"os"
)

func main() {
	var err error
	switch {
	case len(os.Args) >= 2 && os.Args[1] == "profile":
		err = cmdProfile(os.Args[2:])
	case len(os.Args) >= 2 && os.Args[1] == "rules":
		for _, r := range largeRules() {
			fmt.Println(r)
		}
	default:
		fmt.Fprintln(os.Stderr, "bench: on this system only `bench profile` and `bench rules` run; the measuring needs Linux (docs/benchmark.md)")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}
