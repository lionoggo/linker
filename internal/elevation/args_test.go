package elevation

import (
	"reflect"
	"testing"
)

func TestParseArgs(t *testing.T) {
	rest, a, err := ParseArgs([]string{
		"--elevated-tun",
		"--restarted=1234",
		`--home=C:\Users\Owner\AppData\Roaming\linker`,
		"--api-addr=127.0.0.1:9098",
		"--open",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !a.Elevated || a.Restarted != "1234" ||
		a.Home != `C:\Users\Owner\AppData\Roaming\linker` || a.API != "127.0.0.1:9098" {
		t.Fatalf("opts = %+v", a)
	}
	if !reflect.DeepEqual(rest, []string{"--open"}) {
		t.Fatalf("remaining args = %#v", rest)
	}
}

func TestParseArgsSeparateValues(t *testing.T) {
	rest, a, err := ParseArgs([]string{"--restarted", "99", "--home", "/tmp/h", "--unknown", "x"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Restarted != "99" || a.Home != "/tmp/h" || a.Elevated {
		t.Fatalf("opts = %+v", a)
	}
	if !reflect.DeepEqual(rest, []string{"--unknown", "x"}) {
		t.Fatalf("remaining args = %#v", rest)
	}
}

func TestParseArgsMissingValue(t *testing.T) {
	if _, _, err := ParseArgs([]string{"--home"}); err == nil {
		t.Fatal("missing value accepted")
	}
}

func TestCommandLine(t *testing.T) {
	got := CommandLine(42, `C:\Users\a b`, "127.0.0.1:9098")
	want := []string{"--elevated-tun", "--restarted=42", `--home=C:\Users\a b`, "--api-addr=127.0.0.1:9098"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}
