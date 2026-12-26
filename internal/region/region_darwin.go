package region

import (
	"context"
	"os"
	"os/exec"
	"time"
)

// readGlobal reads one of the person's global settings.
func readGlobal(key string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "-g", key).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// systemCountry: System Settings › Language & Region › Region.
func systemCountry() string {
	if c := localeCountry(readGlobal("AppleLocale")); c != "" {
		return c
	}
	return envCountry(os.Getenv)
}

// systemLangs: System Settings › Language & Region, preferred languages.
func systemLangs() []string {
	if tags := plistStrings(readGlobal("AppleLanguages")); len(tags) > 0 {
		return tags
	}
	return envLangs(os.Getenv)
}
