package sysproxy

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestOwnedProxyRestorePreservesOtherProviders(t *testing.T) {
	values := map[string]string{"-getwebproxy": "Enabled: Yes\nServer: 127.0.0.1\nPort: 7890", "-getsecurewebproxy": "Enabled: Yes\nServer: 127.0.0.1\nPort: 6152", "-getsocksfirewallproxy": "Enabled: No"}
	var writes []string
	run := func(args ...string) (string, error) {
		if strings.HasPrefix(args[0], "-get") {
			return values[args[0]], nil
		}
		writes = append(writes, args[0])
		if args[0] == "-setwebproxystate" {
			values["-getwebproxy"] = "Enabled: No"
		}
		return "", nil
	}
	if err := disableOwnedServices([]string{"Wi-Fi"}, run, "127.0.0.1", 7890); err != nil {
		t.Fatal(err)
	}
	if len(writes) != 1 || writes[0] != "-setwebproxystate" {
		t.Fatalf("foreign proxies changed: %v", writes)
	}
	if !strings.Contains(values["-getsecurewebproxy"], "6152") {
		t.Fatal("other provider lost")
	}
}

func TestOwnedProxyRestoreVerifiesWrite(t *testing.T) {
	run := func(...string) (string, error) { return "Enabled: Yes\nServer: 127.0.0.1\nPort: 7890", nil }
	if err := disableOwnedServices([]string{"Wi-Fi"}, run, "127.0.0.1", 7890); err == nil {
		t.Fatal("non-persisting write was accepted")
	}
}

func TestOwnedProxyRestoreSkipsUnreadableAndOddServices(t *testing.T) {
	values := map[string]string{
		"VPN":     "",                                // read fails
		"USB":     "Enabled: Yes\nServer: \nPort: 0", // on, but no server
		"Thunder": "Enabled: Maybe",
		"Wi-Fi":   "Enabled: Yes\nServer: 127.0.0.1\nPort: 7890",
	}
	var writes []string
	run := func(args ...string) (string, error) {
		svc := args[len(args)-1]
		if strings.HasPrefix(args[0], "-get") {
			if svc == "VPN" {
				return "", fmt.Errorf("networksetup -getwebproxy: %w", errRefused)
			}
			return values[svc], nil
		}
		svc = args[1]
		writes = append(writes, svc)
		values[svc] = "Enabled: No"
		return "", nil
	}
	if err := disableOwnedServices([]string{"VPN", "USB", "Thunder", "Wi-Fi"}, run, "127.0.0.1", 7890); err != nil {
		t.Fatal(err)
	}
	if len(writes) != 1 || writes[0] != "Wi-Fi" {
		t.Fatalf("writes %v", writes)
	}
}

// A read that fails for another reason (a timeout) may hide a service that
// still points at Linker: the restore fails, so ownership is kept.
func TestOwnedProxyRestoreReportsUnknownReads(t *testing.T) {
	run := func(args ...string) (string, error) {
		if strings.HasPrefix(args[0], "-get") {
			return "", errors.New("signal: killed")
		}
		return "", nil
	}
	if err := disableOwnedServices([]string{"Wi-Fi"}, run, "127.0.0.1", 7890); err == nil {
		t.Fatal("an unreadable service was treated as restored")
	}
}

func TestNetworksetupErrorOutputIsARefusal(t *testing.T) {
	exit := errors.New("exit status 8")
	// The same marker, but an administrator is needed: not a service's own
	// refusal, which enabling skips.
	if _, err := networksetupResult("-setwebproxy", "** Error: Command requires admin privileges.\n", exit); !errors.Is(err, ErrAdminRequired) || errors.Is(err, errRefused) {
		t.Fatalf("admin refusal: %v", err)
	}
	if _, err := networksetupResult("-getwebproxy", "** Error: Unable to find item in network database.\n", exit); !errors.Is(err, errRefused) {
		t.Fatalf("error output with a failed exit: %v", err)
	}
	if _, err := networksetupResult("-getwebproxy", "", errors.New("signal: killed")); err == nil || errors.Is(err, errRefused) {
		t.Fatalf("a killed command: %v", err)
	}
	if out, err := networksetupResult("-getwebproxy", "Enabled: No\n", nil); err != nil || out == "" {
		t.Fatalf("success: %q %v", out, err)
	}
}
