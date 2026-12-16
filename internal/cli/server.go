package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/server"
	"golang.org/x/term"
)

// serverSystem is the machine `linker server` changes (a fake in tests).
var serverSystem = func() server.System { return server.RealSystem{SetPassword: daemon.SetWebPassword} }

// serverGOOS is runtime.GOOS (tests pretend Linux).
var serverGOOS = runtime.GOOS

// serverResult is what install and uninstall report.
type serverResult struct {
	server.Plan
	Action string `json:"action"` // install, upgrade or uninstall
	DryRun bool   `json:"dry_run,omitempty"`
	Done   bool   `json:"done"`
}

func serverCheck(e *Env) (server.System, error) {
	if serverGOOS != "linux" {
		return nil, &api.Error{Code: api.CodeUnsupported, Message: "linker server is for Linux servers with systemd",
			Suggestion: "on this system run `linker daemon run --web-addr <address:port>` yourself (docs/linux-server.md)"}
	}
	sys := serverSystem()
	if !dry(e) && !sys.Root() {
		return nil, &api.Error{Code: api.CodeUnauthorized, Message: "installing a system service needs root",
			Suggestion: "run it with sudo, or add --dry-run to see what it would do"}
	}
	return sys, nil
}

func serverInstall(_ context.Context, e *Env) (any, error) {
	sys, err := serverCheck(e)
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	req := server.InstallRequest{Exe: exe, Config: server.Config{Bin: e.Str("bin"), Home: e.Str("home-dir"), User: e.Str("user"), WebAddr: e.Str("web-addr")}}
	asked := false
	if e.Bool("password-stdin") {
		if req.Password, err = readNewPassword(e.Stdin); err != nil {
			return nil, err
		}
	}
	p, err := server.PlanInstall(sys, req)
	if errors.Is(err, server.ErrPasswordRequired) {
		switch {
		case dry(e):
			// Install would ask: plan as if it had.
			req.Password, asked = "-", true
		case stdinTerminal(e.Stdin):
			fmt.Fprintf(os.Stderr, "The web UI will listen on %s. Choose the password to sign in with.\n", p.Config.WebAddr)
			if req.Password, err = readNewPassword(e.Stdin); err != nil {
				return nil, err
			}
		default:
			return nil, &api.Error{Code: api.CodeInvalid, Message: "the web UI on " + p.Config.WebAddr + " needs a password, and none is set",
				Suggestion: "pass it on stdin: printf '%s\\n' \"$PW\" | sudo linker server install --password-stdin; or use --web-addr 127.0.0.1:9099 (SSH tunnel or reverse proxy)",
				ReasonCode: "server.password_required"}
		}
		p, err = server.PlanInstall(sys, req)
	}
	if err != nil {
		return nil, serverError(err)
	}
	if asked {
		p.Warnings = append(p.Warnings, "install asks for the web password (or reads it with --password-stdin)")
	}
	if err := server.NeedSystemd(sys); err != nil {
		if !dry(e) {
			return nil, serverError(err)
		}
		p.Warnings = append(p.Warnings, err.Error())
	}
	out := serverResult{Plan: p, Action: "install", DryRun: dry(e)}
	if p.Upgrade {
		out.Action = "upgrade"
	}
	if out.DryRun {
		return out, nil
	}
	if err := server.Execute(sys, p); err != nil {
		return nil, serverError(err)
	}
	out.Done = true
	out.Unit = "" // written; `systemctl cat linker` shows it
	return out, nil
}

func serverUninstall(_ context.Context, e *Env) (any, error) {
	sys, err := serverCheck(e)
	if err != nil {
		return nil, err
	}
	if err := server.NeedSystemd(sys); err != nil {
		return nil, serverError(err)
	}
	p, err := server.PlanUninstall(sys, server.UninstallRequest{Purge: e.Bool("purge")})
	if err != nil {
		return nil, serverError(err)
	}
	out := serverResult{Plan: p, Action: "uninstall", DryRun: dry(e)}
	if out.DryRun {
		return out, nil
	}
	if err := server.Execute(sys, p); err != nil {
		return nil, serverError(err)
	}
	out.Done = true
	return out, nil
}

func serverStatus(_ context.Context, _ *Env) (any, error) {
	if serverGOOS != "linux" {
		return nil, &api.Error{Code: api.CodeUnsupported, Message: "linker server is for Linux servers with systemd"}
	}
	return server.GetStatus(serverSystem()), nil
}

func serverError(err error) error {
	var ae *api.Error
	if errors.As(err, &ae) {
		return err
	}
	return &api.Error{Code: api.CodeInvalid, Message: err.Error(), Suggestion: "see docs/linux-server.md"}
}

func stdinTerminal(in io.Reader) bool {
	f, ok := in.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func humanServerResult(w io.Writer, v any) {
	r := v.(serverResult)
	head := map[string]string{"install": "Install", "upgrade": "Upgrade", "uninstall": "Uninstall"}[r.Action]
	if r.DryRun {
		fmt.Fprintf(w, "%s would (dry run):\n", head)
	} else {
		fmt.Fprintf(w, "%s:\n", head)
	}
	for _, s := range r.Steps {
		fmt.Fprintf(w, "  %-18s %s\n", s.Do, s.Detail)
	}
	if r.DryRun && r.Unit != "" {
		fmt.Fprintf(w, "\n%s:\n%s\n", server.UnitPath, strings.TrimRight(r.Unit, "\n"))
	}
	if r.Done && r.Action != "uninstall" {
		fmt.Fprintf(w, "\nLinker runs as %s. Open the web UI at %s and sign in with the web password.\n", server.UnitName, webURL(r.Config.WebAddr))
		fmt.Fprintf(w, "Logs: journalctl -u linker -f    CLI: sudo -u %s %s --home %s status\n", r.Config.User, r.Config.Bin, r.Config.Home)
	}
	if r.Done && r.Action == "uninstall" {
		fmt.Fprintln(w, "\nLinker's service is removed.")
	}
	for _, msg := range r.Warnings {
		fmt.Fprintf(w, "\nwarning: %s\n", msg)
	}
}

// webURL is where a browser opens the web UI.
func webURL(addr string) string {
	host, port, ok := strings.Cut(addr, ":")
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		host, port, ok = addr[:i], addr[i+1:], true
	}
	if !ok {
		return "http://" + addr + "/"
	}
	switch host {
	case "", "0.0.0.0", "[::]":
		host = "<this server's address>"
	}
	return "http://" + host + ":" + port + "/"
}

func humanServerStatus(w io.Writer, v any) {
	st := v.(server.Status)
	if !st.Installed {
		fmt.Fprintf(w, "No Linker service is installed (%s). Install one: sudo linker server install\n", server.UnitPath)
		return
	}
	fmt.Fprintf(w, "service    %s (%s, %s)\n", server.UnitName, st.Active, st.Enabled)
	fmt.Fprintf(w, "web UI     %s\n", webURL(st.WebAddr))
	switch {
	case st.PasswordSet == nil:
		fmt.Fprintln(w, "password   unknown (run with sudo to see)")
	case *st.PasswordSet:
		fmt.Fprintln(w, "password   set")
	default:
		fmt.Fprintln(w, "password   not set: nobody can sign in (sudo -u "+st.User+" "+st.Bin+" --home "+st.Home+" web password)")
	}
	fmt.Fprintf(w, "home       %s (user %s)\n", st.Home, st.User)
	if st.Version != "" {
		fmt.Fprintf(w, "binary     %s (%s)\n", st.Bin, st.Version)
	} else {
		fmt.Fprintf(w, "binary     %s\n", st.Bin)
	}
}
