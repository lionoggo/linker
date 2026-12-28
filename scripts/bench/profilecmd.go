package main

import (
	"bufio"
	"encoding/base64"
	"flag"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// cmdProfile writes the benchmark's Clash profile pointed at a real
// server, for measuring the desktop apps by hand: Linker, mihomo-based
// clients and Concord then import the same file. It runs on every platform.
//
// Secrets come from the environment or a KEY=VALUE file, never from flags
// (which other users can read in the process list), and are never printed:
//
//	BENCH_SS_KEY              Shadowsocks 2022 key (2022-blake3-aes-128-gcm: base64 of 16 bytes)
//	BENCH_VLESS_UUID          with --vless-server
//	BENCH_REALITY_PUBLIC_KEY  with --vless-server
//	BENCH_REALITY_SHORT_ID    with --vless-server
func cmdProfile(args []string) error {
	fs := flag.NewFlagSet("profile", flag.ContinueOnError)
	size := fs.String("size", "small", "small (1 node, 10 rules) or large (200 nodes, 30,001 rules)")
	server := fs.String("server", "", "the Shadowsocks 2022 server, host:port (required)")
	vless := fs.String("vless-server", "", "a VLESS + REALITY (Vision) server, host:port; without it the large profile's nodes are all Shadowsocks")
	sni := fs.String("reality-sni", "", "the REALITY server name (required with --vless-server)")
	proto := fs.String("proto", "ss", "the protocol of the node in use: ss or vless")
	tun := fs.Bool("tun", false, "turn TUN on in the profile (for mihomo and Concord; in Linker, enhanced mode is a setting)")
	secretsFile := fs.String("secrets", "", "KEY=VALUE file with the BENCH_* secrets (the environment wins)")
	out := fs.String("out", "", "file to write (mode 0600; it holds the secrets) (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *server == "" || *out == "" {
		return fmt.Errorf("--server and --out are required")
	}
	if *size != "small" && *size != "large" {
		return fmt.Errorf("--size is small or large")
	}
	if *proto != "ss" && *proto != "vless" {
		return fmt.Errorf("--proto is ss or vless")
	}
	vals, err := readSecrets(*secretsFile)
	if err != nil {
		return err
	}
	var n nodes
	if n.SSHost, n.SSPort, err = hostPort(*server); err != nil {
		return fmt.Errorf("--server: %v", err)
	}
	n.SSKey = vals["BENCH_SS_KEY"]
	if k, err := base64.StdEncoding.DecodeString(n.SSKey); err != nil || len(k) != 16 {
		return fmt.Errorf("BENCH_SS_KEY must be the server's 2022-blake3-aes-128-gcm key: base64 of 16 bytes")
	}
	if *vless != "" {
		if n.VLESSHost, n.VLESSPort, err = hostPort(*vless); err != nil {
			return fmt.Errorf("--vless-server: %v", err)
		}
		if *sni == "" {
			return fmt.Errorf("--reality-sni is required with --vless-server")
		}
		n.SNI = *sni
		n.UUID, n.RealityPub, n.ShortID = vals["BENCH_VLESS_UUID"], vals["BENCH_REALITY_PUBLIC_KEY"], vals["BENCH_REALITY_SHORT_ID"]
		for k, v := range map[string]string{"BENCH_VLESS_UUID": n.UUID, "BENCH_REALITY_PUBLIC_KEY": n.RealityPub, "BENCH_REALITY_SHORT_ID": n.ShortID} {
			if v == "" {
				return fmt.Errorf("%s is required with --vless-server", k)
			}
		}
	} else if *proto == "vless" {
		return fmt.Errorf("--proto vless needs --vless-server")
	}
	p := profileSpec{large: *size == "large", proto: *proto, tun: *tun}
	yml := clashYAML(p, n, false, "")
	if err := os.WriteFile(*out, []byte(yml), 0o600); err != nil {
		return err
	}
	_ = os.Chmod(*out, 0o600) // an existing file keeps its mode on WriteFile
	desc := fmt.Sprintf("1 node, %d rules", len(smallRules))
	if p.large {
		kinds := "half Shadowsocks 2022, half VLESS + REALITY"
		if n.VLESSHost == "" {
			kinds = "all Shadowsocks 2022"
		}
		desc = fmt.Sprintf("%d nodes (%s), %d rules", largeNodes, kinds, largeRuleCount+1)
	}
	fmt.Fprintf(os.Stderr, "bench: wrote %s: %s profile, %s, mixed port %d\n", *out, *size, desc, mixedPort)
	return nil
}

func hostPort(s string) (string, int, error) {
	h, p, err := net.SplitHostPort(s)
	if err != nil {
		return "", 0, err
	}
	port, err := strconv.Atoi(p)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("bad port %q", p)
	}
	if h == "" {
		return "", 0, fmt.Errorf("no host")
	}
	return h, port, nil
}

// readSecrets reads BENCH_* values from a KEY=VALUE file, then lets the
// environment override them. Values are never echoed back.
func readSecrets(path string) (map[string]string, error) {
	vals := map[string]string{}
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for line := 1; sc.Scan(); line++ {
			l := strings.TrimSpace(sc.Text())
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			k, v, ok := strings.Cut(l, "=")
			if !ok {
				return nil, fmt.Errorf("%s line %d: not KEY=VALUE", path, line)
			}
			vals[strings.TrimSpace(strings.TrimPrefix(k, "export "))] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
		if err := sc.Err(); err != nil {
			return nil, err
		}
	}
	for _, k := range []string{"BENCH_SS_KEY", "BENCH_VLESS_UUID", "BENCH_REALITY_PUBLIC_KEY", "BENCH_REALITY_SHORT_ID"} {
		if v := os.Getenv(k); v != "" {
			vals[k] = v
		}
	}
	return vals, nil
}
