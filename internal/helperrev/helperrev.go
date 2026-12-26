// Package helperrev is the Linker Helper's revision: a fingerprint of the
// code that runs in the Helper (its packages and the modules they use,
// sing-box among them). A Helper reports it; the app reinstalls the Helper
// only when its revision differs from the app's, not on every Linker
// release. revision.txt is generated (`make helper-revision`) and a test
// fails when it is stale (revgen).
package helperrev

import (
	_ "embed"
	"strings"
)

//go:embed revision.txt
var raw string

// Revision is this build's Helper revision.
var Revision = strings.TrimSpace(raw)
