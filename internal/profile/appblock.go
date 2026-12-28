package profile

import (
	"fmt"
	"strings"
)

// AppBlock is one app that gets no network unless Linker carries its
// traffic ("Block when Linker is off"). The block covers every program in
// the app's install folder (the executable's folder, or the one above it
// when that is named after a version, as updaters make them), and the
// operating system keeps it while Linker is not running (Windows: WFP
// filters). It may always reach loopback and the local network.
type AppBlock struct {
	Name string `yaml:"name" json:"name"` // the app as the Apps page names it
	Path string `yaml:"path" json:"path"` // the executable that was marked
}

// BlockedApp is the entry for path, if it is blocked.
func (p *Profile) BlockedApp(path string) (AppBlock, bool) {
	for _, b := range p.AppBlock {
		if strings.EqualFold(b.Path, path) {
			return b, true
		}
	}
	return AppBlock{}, false
}

func (p *Profile) checkAppBlock() []error {
	var errs []error
	seen := map[string]bool{}
	for i, b := range p.AppBlock {
		switch {
		case strings.TrimSpace(b.Name) == "":
			errs = append(errs, fmt.Errorf("app_block[%d]: name is empty", i))
		case strings.TrimSpace(b.Path) == "":
			errs = append(errs, fmt.Errorf("app_block[%d] (%s): path is empty", i, b.Name))
		case seen[strings.ToLower(b.Path)]:
			errs = append(errs, fmt.Errorf("app_block[%d] (%s): %s is listed twice", i, b.Name, b.Path))
		}
		seen[strings.ToLower(b.Path)] = true
	}
	return errs
}
