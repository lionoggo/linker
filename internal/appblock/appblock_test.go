package appblock

import (
	"errors"
	"fmt"
	"regexp"
	"testing"
	"testing/fstest"
)

func TestFolder(t *testing.T) {
	for exe, want := range map[string]string{
		`C:\Users\a\AppData\Local\Discord\app-1.0.9\Discord.exe`:              `C:\Users\a\AppData\Local\Discord`,
		`C:\Program Files\Google\Chrome\Application\chrome.exe`:               `C:\Program Files\Google\Chrome\Application`,
		`C:\Program Files\Google\Chrome\Application\120.0.6099.71\helper.exe`: `C:\Program Files\Google\Chrome\Application`,
		`C:\Tools\v2.1.0\tool.exe`:                                            `C:\Tools`,
		`C:\Program Files\Telegram Desktop\Telegram.exe`:                      `C:\Program Files\Telegram Desktop`,
		`C:\Games\Version2\game.exe`:                                          `C:\Games\Version2`, // not a version number
		`/Applications/Foo.app/Contents/MacOS/Foo`:                            `/Applications/Foo.app/Contents/MacOS`,
	} {
		if got := Folder(exe); got != want {
			t.Errorf("Folder(%q) = %q, want %q", exe, got, want)
		}
	}
}

func TestPathPattern(t *testing.T) {
	re := regexp.MustCompile(PathPattern(`C:\Users\a\AppData\Local\Discord`))
	for p, want := range map[string]bool{
		`C:\Users\a\AppData\Local\Discord\app-1.0.10\Discord.exe`: true,
		`c:\users\a\appdata\local\discord\Update.exe`:             true,
		`C:\Users\a\AppData\Local\DiscordPTB\Discord.exe`:         false,
		`C:\Users\a\AppData\Local\Discord.exe`:                    false,
	} {
		if got := re.MatchString(p); got != want {
			t.Errorf("%q: %v, want %v", p, got, want)
		}
	}
}

func TestScan(t *testing.T) {
	fsys := fstest.MapFS{
		"Update.exe":                   {},
		"app-1.0.9/Discord.exe":        {},
		"app-1.0.9/resources/app.asar": {},
		"app-1.0.9/a/b/deep.exe":       {},
		"app-1.0.9/a/b/c/too-deep.exe": {},
		"README.EXE":                   {},
		"notes.txt":                    {},
	}
	got, err := Scan(fsys, `C:\D\`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`C:\D\README.EXE`, `C:\D\Update.exe`, `C:\D\app-1.0.9\Discord.exe`, `C:\D\app-1.0.9\a\b\deep.exe`}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	many := fstest.MapFS{}
	for i := 0; i <= MaxExes; i++ {
		many[fmt.Sprintf("x%d.exe", i)] = &fstest.MapFile{}
	}
	if _, err := Scan(many, `C:\`); !errors.Is(err, ErrTooBroad) {
		t.Fatalf("err = %v, want ErrTooBroad", err)
	}
}

func TestTargets(t *testing.T) {
	apps := []App{
		{Name: "Discord", Path: `C:\L\Discord\app-1.0.9\Discord.exe`},
		{Name: "Gone", Path: `C:\Gone\gone.exe`},
		{Name: "Linker", Path: `C:\L\Linker\Linker.exe`},
	}
	scan := func(folder string) ([]string, error) {
		switch folder {
		case `C:\L\Discord`:
			return []string{`C:\L\Discord\Update.exe`, `C:\L\Discord\app-1.0.9\discord.exe`}, nil
		case `C:\L\Linker`:
			return []string{`C:\L\Linker\Linker.exe`, `C:\L\Linker\helper.exe`}, nil
		}
		return nil, errors.New("not found")
	}
	got, problems := Targets(apps, `C:\L\Linker\Linker.exe`, scan)
	want := []Target{
		{"Gone", `C:\Gone\gone.exe`},
		{"Discord", `C:\L\Discord\app-1.0.9\Discord.exe`},
		{"Discord", `C:\L\Discord\Update.exe`},
		{"Linker", `C:\L\Linker\helper.exe`},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	if len(problems) != 1 || problems["Gone"] == nil {
		t.Fatalf("problems = %v", problems)
	}
}

func TestSameExes(t *testing.T) {
	if !SameExes([]string{`C:\a.exe`, `C:\B.exe`}, []string{`c:\b.exe`, `C:\A.EXE`}) {
		t.Error("same set, other order and case")
	}
	if SameExes([]string{`C:\a.exe`}, []string{`C:\a.exe`, `C:\b.exe`}) || SameExes([]string{`C:\a.exe`, `C:\a.exe`}, []string{`C:\a.exe`, `C:\b.exe`}) {
		t.Error("different sets")
	}
}
