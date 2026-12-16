package integration

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
)

// Commands an agent may repeat: importing the same link adds nothing the
// second time, and --if-exists makes removing what is gone a no-op.
func TestRepeatedCommandsThroughCLI(t *testing.T) {
	h := newHarness(t)
	link := "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:made-up")) + "@127.0.0.1:9#Twice"
	var res api.ImportResult
	code, out, errs := h.run("node", "import", "--text", link)
	if code != cli.ExitOK || json.Unmarshal([]byte(out), &res) != nil || !res.Changed || len(res.Imported) != 1 {
		t.Fatalf("first import: %d %s %s", code, out, errs)
	}
	// Again, under another name too: the same node, so nothing to add.
	code, out, errs = h.run("node", "import", "--text", link+"\n"+link[:len(link)-len("Twice")]+"Again")
	res = api.ImportResult{}
	if code != cli.ExitOK || json.Unmarshal([]byte(out), &res) != nil || res.Changed || len(res.Imported) != 0 || len(res.Skipped) != 2 {
		t.Fatalf("second import: %d %s %s", code, out, errs)
	}

	for _, args := range [][]string{
		{"rule", "remove", "--rule", "DOMAIN,nowhere.example,DIRECT"},
		{"group", "remove", "--name", "Nope"},
		{"node", "remove", "--name", "Nope"},
		{"sub", "remove", "--name", "nope"},
		{"module", "remove", "--name", "nope"},
		{"rulelist", "remove", "--name", "nope"},
	} {
		if code, _, _ := h.run(args...); code != cli.ExitNotFound {
			t.Errorf("%v without --if-exists: exit %d", args, code)
		}
		code, out, errs := h.run(append(args, "--if-exists")...)
		var ch api.Change
		if code != cli.ExitOK || json.Unmarshal([]byte(out), &ch) != nil || ch.Changed || ch.Applied {
			t.Errorf("%v --if-exists: %d %s %s", args, code, out, errs)
		}
	}
	// When it is there, --if-exists removes it as usual.
	code, out, _ = h.run("node", "remove", "--name", "Twice", "--if-exists")
	var ch api.Change
	if code != cli.ExitOK || json.Unmarshal([]byte(out), &ch) != nil || !ch.Changed {
		t.Fatalf("remove existing: %d %s", code, out)
	}
}
