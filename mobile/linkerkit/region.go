package linkerkit

import (
	"strings"
	"sync"

	"github.com/chenhg5/linker/internal/region"
)

var systemRegion struct {
	sync.Mutex
	id string
}

// SetSystemRegion tells Linker the phone's country (an ISO 3166 code such
// as "RU", "" when unknown) and languages (tags separated by commas, the
// preferred one first). Call it before NewManager: a new profile sends that
// country's sites directly, for the countries Linker has rules for. An
// existing profile does not change.
func SetSystemRegion(country, languages string) {
	systemRegion.Lock()
	defer systemRegion.Unlock()
	systemRegion.id = region.Detect(country, strings.Split(languages, ","))
}

// startRegion is the region a new profile starts with; China when the app
// did not say.
func startRegion() string {
	systemRegion.Lock()
	defer systemRegion.Unlock()
	return systemRegion.id
}
