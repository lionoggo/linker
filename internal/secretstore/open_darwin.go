package secretstore

import (
	"os"
)

func open(home string) Store {
	run := runSecurity
	if _, err := os.Stat("/usr/bin/security"); err != nil {
		run = nil
	}
	return darwinStore(home, os.Geteuid(), run)
}
