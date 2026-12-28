// Command gen writes internal/helperrev/revision.txt (make helper-revision).
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/chenhg5/linker/internal/helperrev/revgen"
)

func main() {
	wd, err := os.Getwd()
	if err == nil {
		wd, err = revgen.FindRoot(wd)
	}
	var rev string
	if err == nil {
		rev, err = revgen.Compute(wd)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(wd, "internal", "helperrev", "revision.txt"), []byte(rev+"\n"), 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper-revision:", err)
		os.Exit(1)
	}
	fmt.Println("helper revision", rev)
}
