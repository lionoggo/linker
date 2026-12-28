package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
)

// webPassword is `linker web password`: it sets (or with --clear removes)
// the password of the LAN web UI in the home folder. It does not need the
// daemon, which reads the file at each sign-in.
func webPassword(_ context.Context, e *Env) (any, error) {
	out := api.WebPasswordInfo{File: daemon.WebPasswordPath(e.Home), DryRun: dry(e)}
	if e.Bool("clear") {
		if !out.DryRun {
			if err := daemon.SetWebPassword(e.Home, ""); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	pw, err := readNewPassword(e.Stdin)
	if err != nil {
		return nil, err
	}
	out.PasswordSet = true
	if out.DryRun {
		return out, nil
	}
	return out, daemon.SetWebPassword(e.Home, pw)
}

// readNewPassword asks twice, without echo, on a terminal; otherwise it
// reads the first line of stdin (`echo ... | linker web password`).
func readNewPassword(in io.Reader) (string, error) {
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(os.Stderr, "New web password: ")
		a, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		fmt.Fprint(os.Stderr, "Again: ")
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if string(a) != string(b) {
			return "", &api.Error{Code: api.CodeBadRequest, Message: "the two passwords differ", Suggestion: "run the command again"}
		}
		return string(a), nil
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", &api.Error{Code: api.CodeBadRequest, Message: "no password given", Suggestion: "type it when asked, or pipe it: printf '%s\\n' \"$PW\" | linker web password"}
	}
	return line, nil
}

func humanWebPassword(w io.Writer, v any) {
	i := v.(api.WebPasswordInfo)
	switch {
	case i.PasswordSet:
		fmt.Fprintf(w, "web password set (%s); sessions signed in with the old one end\n", i.File)
	default:
		fmt.Fprintf(w, "web password removed (%s); nobody can sign in to the web UI\n", i.File)
	}
}

func humanWebLoginLink(w io.Writer, v any) {
	l := v.(api.WebLoginLink)
	if l.DryRun {
		fmt.Fprintf(w, "would make a sign-in link that works once within %d s\n", l.ExpiresIn)
	} else {
		fmt.Fprintf(w, "open http://<router>:<web port>%s within %d s; it works once\n", l.Path, l.ExpiresIn)
	}
	switch web := l.Web; {
	case web == nil:
	case len(web.Listening) > 0 && web.Error == "":
		fmt.Fprintf(w, "the web UI is on %s\n", strings.Join(web.Listening, ", "))
	case len(web.Listening) > 0:
		fmt.Fprintf(w, "the web UI is on %s, not everywhere %s asks for: %s\n", strings.Join(web.Listening, ", "), web.Addr, web.Error)
	default:
		fmt.Fprintf(w, "the web UI is not served yet (%s): %s\n", web.Addr, web.Error)
	}
}
