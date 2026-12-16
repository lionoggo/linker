package secretstore

import "path/filepath"

func open(home string) Store { return &dpapiStore{dir: filepath.Join(home, "secrets")} }
