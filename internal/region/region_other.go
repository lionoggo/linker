//go:build !darwin && !windows

package region

import "os"

func systemCountry() string { return envCountry(os.Getenv) }

func systemLangs() []string { return envLangs(os.Getenv) }
