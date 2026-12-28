//go:build linux

// Command bench measures Linker's proxy core against other cores (mihomo,
// Concord, the official sing-box) on one Linux machine, in two private
// network namespaces joined by a veth pair: no real nodes and no internet
// traffic. `make bench` runs it; docs/benchmark.md describes the method.
//
//	bench fetch   --cache DIR [--clients ...]          download and verify the pinned cores
//	bench run     --linker BIN --cache DIR --out DIR   measure (root, inside `unshare -n`)
//	bench soak    --linker BIN --cache DIR --out DIR --duration 24h
//	bench compare --baseline FILE --result FILE        fail when a number is >15% worse
//	bench rules                                        print the large profile's rules
//	bench profile --size large --server host:port --out FILE
//	                                                   the profile for a real server (desktop runs; every platform)
//	bench origin  ...                                  internal: the origin servers
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "fetch":
		err = cmdFetch(args)
	case "run":
		err = cmdRun(args)
	case "soak":
		err = cmdSoak(args)
	case "compare":
		err = cmdCompare(args)
	case "profile":
		err = cmdProfile(args)
	case "rules":
		for _, r := range largeRules() {
			fmt.Println(r)
		}
	case "origin":
		err = cmdOrigin(args)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: bench fetch|run|soak|compare|rules|profile [flags] (see docs/benchmark.md)")
	os.Exit(2)
}

// options shared by run and soak.
type options struct {
	linker   string
	cache    string
	out      string
	clients  []string
	runs     int
	quick    bool
	cpus     cpuLayout
	memLoad  time.Duration
	memAfter time.Duration
	conns    int
	tun      bool
	resume   bool
	duration time.Duration // soak
}

func parseOptions(name string, args []string) (*options, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	o := &options{}
	var clients, cpus string
	fs.StringVar(&o.linker, "linker", "bin/linker", "linker binary (make build)")
	fs.StringVar(&o.cache, "cache", "", "folder of the downloaded cores (bench fetch)")
	fs.StringVar(&o.out, "out", "", "folder for results and logs")
	fs.StringVar(&clients, "clients", "linker,mihomo,concord,sing-box", "cores to measure, comma-separated")
	fs.IntVar(&o.runs, "runs", 5, "rounds; each starts every core afresh, in a rotating order")
	fs.BoolVar(&o.quick, "quick", false, "leave out the memory-under-load test")
	fs.StringVar(&cpus, "cpus", "", "CPU layout core=0-1,server=2,load=3 (default: that on 4+ CPUs, no pinning on fewer)")
	fs.DurationVar(&o.memLoad, "mem-load", 5*time.Minute, "memory test: how long the connections stay open")
	fs.DurationVar(&o.memAfter, "mem-after", 10*time.Minute, "memory test: how long after they close the last reading is taken")
	fs.IntVar(&o.conns, "conns", 1000, "memory test: concurrent connections")
	fs.BoolVar(&o.tun, "tun", true, "also measure each core in TUN mode")
	fs.BoolVar(&o.resume, "resume", false, "go on with the rounds an interrupted run left in --out (same flags)")
	fs.DurationVar(&o.duration, "duration", 24*time.Hour, "soak: how long")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	for _, c := range strings.Split(clients, ",") {
		if c = strings.TrimSpace(c); c != "" {
			if !knownClient(c) {
				return nil, fmt.Errorf("unknown client %q (linker, mihomo, concord, sing-box)", c)
			}
			o.clients = append(o.clients, c)
		}
	}
	var err error
	if o.cpus, err = parseCPUs(cpus); err != nil {
		return nil, err
	}
	if o.out == "" {
		return nil, fmt.Errorf("--out is required")
	}
	return o, nil
}

func knownClient(c string) bool {
	switch c {
	case "linker", "mihomo", "concord", "sing-box":
		return true
	case "sing-box-nofp", "sing-box-nosniff", "sing-box-bare":
		return true // experiments; see singboxCore
	}
	return false
}
