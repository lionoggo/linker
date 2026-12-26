package sysproxy

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// fakeMac stands in for networksetup: proxies by service and kind.
type fakeMac struct {
	on      map[string]string // "Wi-Fi/webproxy" -> host:port while on
	writes  []string
	fail    string // a command that fails
	failErr error  // with this error (default: "refused")
}

func (f *fakeMac) run(args ...string) (string, error) {
	if args[0] == "-listallnetworkservices" {
		return "An asterisk (*) denotes that a network service is disabled.\nWi-Fi\nUSB LAN\n*Old\n", nil
	}
	cmd := strings.Join(args, " ")
	if f.fail != "" && strings.HasPrefix(cmd, f.fail) {
		if f.failErr != nil {
			return "", f.failErr
		}
		return "", errors.New("refused")
	}
	if kind, ok := strings.CutPrefix(args[0], "-get"); ok {
		server, on := f.on[args[1]+"/"+kind]
		host, port, _ := strings.Cut(server, ":")
		yes := map[bool]string{true: "Yes", false: "No"}[on]
		return fmt.Sprintf("Enabled: %s\nServer: %s\nPort: %s\nAuthenticated Proxy Enabled: 0\n", yes, host, port), nil
	}
	f.writes = append(f.writes, cmd)
	switch kind := strings.TrimPrefix(args[0], "-set"); {
	case kind == "proxybypassdomains":
	case strings.HasSuffix(kind, "state"):
		delete(f.on, args[1]+"/"+strings.TrimSuffix(kind, "state"))
	default:
		f.on[args[1]+"/"+kind] = args[2] + ":" + args[3]
	}
	return "", nil
}

func TestNetworkSetupEnableAndGet(t *testing.T) {
	f := &fakeMac{on: map[string]string{}}
	n := networkSetup{run: f.run}
	if err := n.enable("127.0.0.1", 7890); err != nil {
		t.Fatal(err)
	}
	if len(f.on) != 6 || f.on["USB LAN/socksfirewallproxy"] != "127.0.0.1:7890" {
		t.Fatalf("set %v", f.on)
	}
	if !slices.Contains(f.writes, "-setproxybypassdomains Wi-Fi localhost 127.0.0.1 ::1 *.local 10.* 172.16.* 192.168.*") {
		t.Fatalf("writes %v", f.writes)
	}
	st, err := n.get()
	if err != nil || !st.Enabled || st.Server != "127.0.0.1:7890" || !slices.Equal(st.Services, []string{"Wi-Fi", "USB LAN"}) {
		t.Fatalf("%+v %v", st, err)
	}
	if err := n.disable(); err != nil || len(f.on) != 0 {
		t.Fatalf("%v %v", err, f.on)
	}
}

func TestAdminRequired(t *testing.T) {
	if !adminRequired(14, "") || !adminRequired(1, "** Error: Command requires admin privileges.") || adminRequired(4, "** Error: The parameters were not valid.") || adminRequired(0, "") {
		t.Fatal("wrong")
	}
}

// Needing an administrator stops at the first command and comes back as it
// was, for the caller to recognise (one service's own refusal does not:
// TestEnableServicesSkipsARefusingService).
func TestNetworkSetupAdminRefusal(t *testing.T) {
	denied := fmt.Errorf("networksetup -setwebproxy: %w", ErrAdminRequired)
	f := &fakeMac{on: map[string]string{}, fail: "-setwebproxy Wi-Fi", failErr: denied}
	if err := (networkSetup{run: f.run}).enable("127.0.0.1", 7890); err != denied {
		t.Fatalf("enable: %v", err)
	}
	if len(f.on) != 0 {
		t.Fatalf("set %v after the refusal", f.on)
	}
	f = &fakeMac{on: map[string]string{"Wi-Fi/webproxy": "127.0.0.1:7890"}, fail: "-setwebproxystate Wi-Fi", failErr: denied}
	if err := (networkSetup{run: f.run}).disable(); err != denied {
		t.Fatalf("disable: %v", err)
	}
}
