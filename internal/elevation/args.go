package elevation

import (
	"fmt"
	"strconv"
	"strings"
)

// Args is what the elevated copy is told on its command line.
type Args struct {
	Elevated  bool   // turn enhanced mode on after starting
	Restarted string // PID of the ordinary instance it replaces
	Home      string // profile directory (UAC may not carry env)
	API       string // loopback API address
}

// CommandLine is the argument list for the elevated copy.
func CommandLine(pid int, home, api string) []string {
	return []string{
		"--elevated-tun",
		"--restarted=" + strconv.Itoa(pid),
		"--home=" + home,
		"--api-addr=" + api,
	}
}

// ParseArgs separates the elevated copy's own arguments from everything
// else (links, app switches), so the normal startup path sees only the
// latter. Both --name=value and --name value are accepted.
func ParseArgs(args []string) (rest []string, a Args, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, hasValue := strings.Cut(arg, "=")
		take := func() (string, error) {
			if hasValue {
				return value, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("missing value for %s", name)
			}
			i++
			return args[i], nil
		}
		switch name {
		case "--elevated-tun":
			a.Elevated = true
		case "--restarted":
			v, e := take()
			if e != nil {
				return nil, Args{}, e
			}
			a.Restarted = v
		case "--home":
			v, e := take()
			if e != nil {
				return nil, Args{}, e
			}
			a.Home = v
		case "--api-addr":
			v, e := take()
			if e != nil {
				return nil, Args{}, e
			}
			a.API = v
		default:
			rest = append(rest, arg)
		}
	}
	return rest, a, nil
}
