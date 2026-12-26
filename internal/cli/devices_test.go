package cli

import (
	bytebuf "bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
)

func TestDeviceMACNameAndRouteCLIAPI(t *testing.T) {
	home := t.TempDir()
	svc, err := daemon.New(daemon.Config{Home: home, Core: backupCLICore{}, SystemProxy: backupCLIProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(daemon.Handler(svc, "fixture-auth"))
	defer srv.Close()
	ep, _ := json.Marshal(daemon.Endpoint{Addr: strings.TrimPrefix(srv.URL, "http://"), Token: "fixture-auth"})
	if err := os.WriteFile(filepath.Join(home, "daemon.json"), ep, 0600); err != nil {
		t.Fatal(err)
	}
	run := func(want int, args ...string) string {
		t.Helper()
		var out, errs bytebuf.Buffer
		if code := Main(append([]string{"--home", home, "--json"}, args...), strings.NewReader(""), &out, &errs); code != want {
			t.Fatalf("%v: exit %d, want %d: %s %s", args, code, want, out.String(), errs.String())
		}
		return out.String()
	}
	mac := "02:00:00:00:00:01"
	run(ExitDryRun, "device", "name", "--mac", mac, "--name", "客厅 TV", "--dry-run")
	if strings.Contains(run(ExitOK, "device", "list"), "客厅 TV") {
		t.Fatal("dry-run persisted a name")
	}
	run(ExitOK, "device", "name", "--mac", mac, "--name", "客厅 TV")
	run(ExitDryRun, "device", "route", "--mac", mac, "--via", "direct", "--dry-run")
	run(ExitOK, "device", "route", "--mac", mac, "--via", "direct")
	var list api.DeviceList
	if err := json.Unmarshal([]byte(run(ExitOK, "device", "list")), &list); err != nil || len(list.Devices) != 1 {
		t.Fatal(list, err)
	}
	d := list.Devices[0]
	if d.MAC != mac || d.Name != "客厅 TV" || d.Route != "direct" || d.IP != "" {
		t.Fatal("offline MAC target did not preserve identity/name/route", d)
	}
	run(ExitOK, "device", "name", "--mac", mac, "--name", "")
	if strings.Contains(run(ExitOK, "device", "list"), "客厅 TV") {
		t.Fatal("empty name did not clear")
	}
}
