// Package cli is the `linker` command line. Commands are `noun verb` with
// long flags; output is JSON when stdout is not a terminal (or with
// --json); errors are structured with a code, a suggestion and retryable;
// exit codes differ per error type; state-changing commands take --dry-run.
// `linker schema` prints every command from the same table that drives
// parsing and help.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/client"
	"github.com/chenhg5/linker/internal/version"
)

// Exit codes.
const (
	ExitOK          = 0
	ExitInternal    = 1
	ExitUsage       = 2
	ExitNotFound    = 3
	ExitAuth        = 4
	ExitInvalid     = 5
	ExitUnavailable = 6
	ExitUnsupported = 7
	ExitDryRun      = 10
)

var exitForCode = map[string]int{
	api.CodeBadRequest:   ExitUsage,
	api.CodeNotFound:     ExitNotFound,
	api.CodeUnauthorized: ExitAuth,
	api.CodeInvalid:      ExitInvalid,
	api.CodeConflict:     ExitInvalid,
	api.CodeUnavailable:  ExitUnavailable,
	api.CodeUnsupported:  ExitUnsupported,
	api.CodeInternal:     ExitInternal,
}

// FlagKind is the type of a flag value.
type FlagKind string

// Flag kinds.
const (
	KindString  FlagKind = "string"
	KindBool    FlagKind = "bool"
	KindInt     FlagKind = "int"
	KindStrings FlagKind = "strings" // repeatable
	// KindOnOff turns a setting on or off, and leaving it out keeps it:
	// --name (on), --name=false, --name false, --no-name (off).
	KindOnOff FlagKind = "on-off"
)

// FlagSpec describes one flag.
type FlagSpec struct {
	Name     string   `json:"name"`
	Kind     FlagKind `json:"type"`
	Usage    string   `json:"usage"`
	Required bool     `json:"required,omitempty"`
	Default  string   `json:"default,omitempty"`
	// Enum lists the only values the flag takes (each value, for a
	// repeatable flag). The CLI refuses others before calling the daemon.
	Enum []string `json:"enum,omitempty"`
}

// Command is one `noun verb` command.
type Command struct {
	Noun    string     `json:"noun"`
	Verb    string     `json:"verb"`
	Summary string     `json:"summary"`
	Flags   []FlagSpec `json:"flags,omitempty"`
	// DryRun marks state-changing commands that accept --dry-run.
	DryRun  bool   `json:"dry_run,omitempty"`
	Example string `json:"example,omitempty"`
	// Examples are more uses (moreExamples), shown with Example.
	Examples []string `json:"examples,omitempty"`
	Run      runFunc  `json:"-"`
	Human    humanFn  `json:"-"`
	Local    bool     `json:"-"` // does not need the daemon
	// Aliases are other names for the command ("noun verb"), shown in
	// linker schema and accepted wherever the name is.
	Aliases []string `json:"aliases,omitempty"`
}

type runFunc func(ctx context.Context, e *Env) (any, error)
type humanFn func(w io.Writer, v any)

// Env is passed to a running command.
type Env struct {
	Home   string
	Stdin  io.Reader
	Stdout io.Writer
	// JSON is set when output is JSON (--json, or stdout is not a
	// terminal), for commands that write as they go.
	JSON   bool
	vals   map[string]any
	set    map[string]bool // flags given on the command line
	client *client.Client
}

// Has reports whether the flag was given (even as an empty value).
func (e *Env) Has(name string) bool { return e.set[name] }

// Str returns a string flag.
func (e *Env) Str(name string) string { return *(e.vals[name].(*string)) }

// Bool returns a bool flag.
func (e *Env) Bool(name string) bool { return *(e.vals[name].(*bool)) }

// Int returns an int flag.
func (e *Env) Int(name string) int { return *(e.vals[name].(*int)) }

// Strs returns a repeatable string flag.
func (e *Env) Strs(name string) []string { return *(e.vals[name].(*multi)) }

// Client returns the daemon client.
func (e *Env) Client() (*client.Client, error) {
	if e.client != nil {
		return e.client, nil
	}
	c, err := client.New(e.Home)
	if err != nil {
		return nil, err
	}
	e.client = c
	return c, nil
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func (c *Command) name() string {
	if c.Verb == "" {
		return c.Noun
	}
	return c.Noun + " " + c.Verb
}

// Main runs the CLI and returns the exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	global := flag.NewFlagSet("linker", flag.ContinueOnError)
	global.SetOutput(io.Discard)
	home := global.String("home", "", "data directory (default: LINKER_HOME or the user config dir)")
	asJSON := global.Bool("json", false, "force JSON output")
	help := global.Bool("help", false, "show help")
	global.BoolVar(help, "h", false, "show help")
	showVersion := global.Bool("version", false, "print the Linker version")
	if err := global.Parse(args); err != nil {
		jsonOut := !isTerminal(stdout) || slices.Contains(args, "--json") || slices.Contains(args, "-json")
		return fail(stderr, jsonOut, &api.Error{Code: api.CodeBadRequest, Message: err.Error(),
			Suggestion: "global flags are --home, --json and --help, before the command; run `linker --help`"})
	}
	rest := global.Args()
	jsonOut := *asJSON || !isTerminal(stdout)
	if *showVersion {
		if jsonOut {
			writeJSON(stdout, map[string]string{"version": version.Version})
		} else {
			fmt.Fprintf(stdout, "linker %s\n", version.Version)
		}
		return ExitOK
	}
	if *help || len(rest) == 0 {
		printHelp(stdout, nil)
		return ExitOK
	}
	if rest[0] == "help" {
		return helpFor(stdout, stderr, jsonOut, rest[1:])
	}
	cmd, flagArgs := find(rest)
	if cmd == nil {
		if group := nounCommands(rest[0]); len(group) > 0 {
			if len(rest) == 2 && (rest[1] == "--help" || rest[1] == "-h") {
				printGroupHelp(stdout, rest[0], group)
				return ExitOK
			}
			msg := fmt.Sprintf("unknown command %q", strings.Join(rest, " "))
			if len(rest) == 1 || strings.HasPrefix(rest[1], "-") {
				msg = fmt.Sprintf("%q needs a verb", rest[0])
			}
			return fail(stderr, jsonOut, &api.Error{Code: api.CodeBadRequest, Message: msg,
				Suggestion: fmt.Sprintf("verbs: %s; run `linker %s --help`", strings.Join(verbs(group), ", "), rest[0])})
		}
		return fail(stderr, jsonOut, &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf("unknown command %q", strings.Join(rest, " ")),
			Suggestion: "run `linker --help` or `linker schema`"})
	}
	fs := flag.NewFlagSet(cmd.name(), flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	env := &Env{Stdin: stdin, Stdout: stdout, vals: map[string]any{}}
	for _, f := range cmd.Flags {
		switch f.Kind {
		case KindString:
			env.vals[f.Name] = fs.String(f.Name, f.Default, f.Usage)
		case KindBool:
			env.vals[f.Name] = fs.Bool(f.Name, f.Default == "true", f.Usage)
		case KindInt:
			v := 0
			fmt.Sscan(f.Default, &v)
			env.vals[f.Name] = fs.Int(f.Name, v, f.Usage)
		case KindStrings:
			m := &multi{}
			fs.Var(m, f.Name, f.Usage)
			env.vals[f.Name] = m
		case KindOnOff:
			v := new(string)
			fs.Var(onOff{v}, f.Name, f.Usage)
			env.vals[f.Name] = v
		}
	}
	if cmd.DryRun {
		env.vals["dry-run"] = fs.Bool("dry-run", false, "validate and show the change without applying it")
	}
	cmdHelp := fs.Bool("help", false, "show help")
	fs.BoolVar(cmdHelp, "h", false, "show help")
	if err := fs.Parse(onOffArgs(cmd, flagArgs)); err != nil {
		return fail(stderr, jsonOut, &api.Error{Code: api.CodeBadRequest, Message: err.Error(), Suggestion: "run `linker " + cmd.name() + " --help`"})
	}
	env.set = map[string]bool{}
	fs.Visit(func(f *flag.Flag) { env.set[f.Name] = true })
	if *cmdHelp {
		printHelp(stdout, cmd)
		return ExitOK
	}
	if fs.NArg() > 0 {
		return fail(stderr, jsonOut, &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf("unexpected argument %q", fs.Arg(0)),
			Suggestion: "values go in long flags; run `linker " + cmd.name() + " --help`"})
	}
	for _, f := range cmd.Flags {
		if !f.Required {
			continue
		}
		missing := false
		switch f.Kind {
		case KindString:
			missing = env.Str(f.Name) == ""
		case KindStrings:
			missing = len(env.Strs(f.Name)) == 0
		}
		if missing {
			return fail(stderr, jsonOut, &api.Error{Code: api.CodeBadRequest, Message: "--" + f.Name + " is required",
				Suggestion: "run `linker " + cmd.name() + " --help`"})
		}
	}
	if err := checkEnums(cmd, env); err != nil {
		return fail(stderr, jsonOut, err)
	}
	if *home != "" {
		env.Home = *home
	} else {
		h, err := defaultHome()
		// The Linker Helper runs as a system service, where launchd sets no
		// $HOME; its commands do not use Linker's data folder.
		if err != nil && cmd.Noun != "helper" {
			return fail(stderr, jsonOut, err)
		}
		env.Home = h
	}
	env.JSON = jsonOut
	ctx, cancel := signalContext()
	defer cancel()
	out, err := cmd.Run(ctx, env)
	warnOldCLI(stderr, jsonOut, env.client)
	if err != nil {
		return fail(stderr, jsonOut, err)
	}
	if out != nil {
		if jsonOut || cmd.Human == nil {
			writeJSON(stdout, out)
		} else {
			cmd.Human(stdout, out)
		}
	}
	if cmd.DryRun && env.Bool("dry-run") {
		return ExitDryRun
	}
	return ExitOK
}

// nounCommands are the commands of one noun (or an alias's noun, such as
// subscription for sub), in declaration order.
func nounCommands(noun string) []*Command {
	var out []*Command
	for _, c := range commands {
		if c.Verb == "" {
			continue
		}
		match := c.Noun == noun
		for _, a := range c.Aliases {
			if strings.HasPrefix(a, noun+" ") {
				match = true
			}
		}
		if match {
			out = append(out, c)
		}
	}
	return out
}

func verbs(cmds []*Command) []string {
	var out []string
	for _, c := range cmds {
		out = append(out, c.Verb)
	}
	return out
}

// helpFor answers `linker help [noun [verb]]`.
func helpFor(stdout, stderr io.Writer, jsonOut bool, args []string) int {
	if len(args) == 0 {
		printHelp(stdout, nil)
		return ExitOK
	}
	if cmd, rest := find(args); cmd != nil && len(rest) == 0 {
		printHelp(stdout, cmd)
		return ExitOK
	}
	if group := nounCommands(args[0]); len(group) > 0 && len(args) == 1 {
		printGroupHelp(stdout, args[0], group)
		return ExitOK
	}
	return fail(stderr, jsonOut, &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf("no help for %q", strings.Join(args, " ")),
		Suggestion: "run `linker --help` for the commands"})
}

// printGroupHelp lists one noun's verbs, one line each.
func printGroupHelp(w io.Writer, noun string, cmds []*Command) {
	fmt.Fprintf(w, "linker %s — %d commands\n\n", noun, len(cmds))
	for _, c := range cmds {
		fmt.Fprintf(w, "  %-28s %s\n", "linker "+c.name(), c.Summary)
	}
	fmt.Fprintf(w, "\nRun `linker %s <verb> --help` (or `linker help %s <verb>`) for its flags and an example.\n", noun, noun)
}

func find(args []string) (*Command, []string) {
	// Verbs of two words ("device gateway on").
	if len(args) >= 3 {
		for _, c := range commands {
			if c.Noun == args[0] && c.Verb == args[1]+" "+args[2] {
				return c, args[3:]
			}
		}
	}
	if len(args) >= 2 {
		for _, c := range commands {
			if c.Noun == args[0] && c.Verb == args[1] {
				return c, args[2:]
			}
			for _, a := range c.Aliases {
				if a == args[0]+" "+args[1] {
					return c, args[2:]
				}
			}
		}
	}
	for _, c := range commands {
		if c.Verb == "" && c.Noun == args[0] {
			return c, args[1:]
		}
	}
	return nil, nil
}

func fail(stderr io.Writer, jsonOut bool, err error) int {
	var ae *api.Error
	if !errors.As(err, &ae) {
		ae = &api.Error{Code: api.CodeInternal, Message: err.Error()}
	}
	if jsonOut {
		b, _ := json.Marshal(ae)
		fmt.Fprintln(stderr, string(b))
	} else {
		fmt.Fprintf(stderr, "error: %s\n", ae.Message)
		for _, d := range ae.Details {
			fmt.Fprintf(stderr, "  - %s\n", d)
		}
		if ae.Suggestion != "" {
			fmt.Fprintf(stderr, "hint: %s\n", ae.Suggestion)
		}
	}
	if code, ok := exitForCode[ae.Code]; ok {
		return code
	}
	return ExitInternal
}

func writeJSON(w io.Writer, v any) {
	if raw, ok := v.(json.RawMessage); ok {
		var buf any
		if json.Unmarshal(raw, &buf) == nil {
			v = buf
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// onOff is a KindOnOff flag's value: "true", "false", or "" when not given.
type onOff struct{ v *string }

func (o onOff) String() string {
	if o.v == nil {
		return ""
	}
	return *o.v
}
func (o onOff) IsBoolFlag() bool { return true }
func (o onOff) Set(s string) error {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "on", "yes":
		s = "true"
	case "off", "no":
		s = "false"
	}
	b, err := strconv.ParseBool(s)
	if err != nil {
		return fmt.Errorf("want true or false")
	}
	*o.v = strconv.FormatBool(b)
	return nil
}

// onOffArgs reads the forms on-off flags take: "--name false" (a value
// after a space, as these flags always took) becomes --name=false, and
// --no-name becomes --name=false.
func onOffArgs(cmd *Command, args []string) []string {
	onoff := map[string]bool{}
	for _, f := range cmd.Flags {
		if f.Kind == KindOnOff {
			onoff[f.Name] = true
		}
	}
	if len(onoff) == 0 {
		return args
	}
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(out, args[i:]...)
		}
		name := strings.TrimLeft(a, "-")
		if !strings.HasPrefix(a, "-") || strings.Contains(name, "=") {
			out = append(out, a)
			continue
		}
		if n, ok := strings.CutPrefix(name, "no-"); ok && onoff[n] {
			out = append(out, "--"+n+"=false")
			continue
		}
		if onoff[name] && i+1 < len(args) {
			if _, err := strconv.ParseBool(args[i+1]); err == nil {
				out = append(out, "--"+name+"="+args[i+1])
				i++
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

// allExamples are Example and then Examples.
func (c *Command) allExamples() []string {
	var out []string
	if c.Example != "" {
		out = append(out, c.Example)
	}
	return append(out, c.Examples...)
}

// checkEnums refuses a value outside a flag's Enum as a usage error that
// names the allowed values, before anything reaches the daemon.
func checkEnums(cmd *Command, env *Env) error {
	for _, f := range cmd.Flags {
		if len(f.Enum) == 0 || !env.set[f.Name] {
			continue
		}
		var vals []string
		switch f.Kind {
		case KindString:
			vals = []string{env.Str(f.Name)}
		case KindStrings:
			for _, v := range env.Strs(f.Name) {
				vals = append(vals, strings.Split(v, ",")...)
			}
		}
		for _, v := range vals {
			if v = strings.TrimSpace(v); v != "" && !slices.Contains(f.Enum, v) {
				return &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf("--%s %q: want %s", f.Name, v, strings.Join(f.Enum, ", ")),
					Suggestion: fmt.Sprintf("--%s takes %s", f.Name, strings.Join(f.Enum, "|"))}
			}
		}
	}
	return nil
}

func printHelp(w io.Writer, c *Command) {
	if c != nil {
		fmt.Fprintf(w, "linker %s — %s\n", c.name(), c.Summary)
		// Examples first: they say most about how a command is used.
		if ex := c.allExamples(); len(ex) > 0 {
			fmt.Fprintf(w, "\nExamples:\n")
			for _, e := range ex {
				fmt.Fprintf(w, "  %s\n", e)
			}
		}
		fmt.Fprintf(w, "\nFlags:\n")
		for _, f := range c.Flags {
			req := ""
			if f.Required {
				req = " (required)"
			}
			kind := string(f.Kind)
			if len(f.Enum) > 0 {
				kind = strings.Join(f.Enum, "|")
			}
			if f.Kind == KindOnOff {
				fmt.Fprintf(w, "  --%s[=true|false], --no-%s%s\n      %s\n", f.Name, f.Name, req, f.Usage)
				continue
			}
			if f.Kind == KindStrings {
				kind += ", repeatable"
				if len(f.Enum) == 0 {
					kind = "string, repeatable"
				}
			}
			fmt.Fprintf(w, "  --%s <%s>%s\n      %s\n", f.Name, kind, req, f.Usage)
		}
		if c.DryRun {
			fmt.Fprintf(w, "  --dry-run\n      validate and show the change without applying it (exit 10)\n")
		}
		if len(c.Aliases) > 0 {
			fmt.Fprintf(w, "\nAlso: linker %s\n", strings.Join(c.Aliases, ", linker "))
		}
		return
	}
	fmt.Fprintln(w, "linker — an agent-friendly proxy client (sing-box core)")
	fmt.Fprintln(w, "\nUsage: linker [--home DIR] [--json] <noun> <verb> [--flags]")
	fmt.Fprintln(w, "       linker <noun> --help | linker help <noun> [verb] | linker --version")
	shown := map[*Command]bool{}
	for _, g := range helpGroups {
		fmt.Fprintf(w, "\n%s:\n", g.Title)
		for _, n := range g.Nouns {
			for _, c := range commands {
				if c.Noun == n && !shown[c] {
					shown[c] = true
					fmt.Fprintf(w, "  %-24s %s\n", c.name(), c.Summary)
				}
			}
		}
	}
	var rest []*Command
	for _, c := range commands {
		if !shown[c] {
			rest = append(rest, c)
		}
	}
	if len(rest) > 0 {
		sort.SliceStable(rest, func(i, j int) bool { return rest[i].Noun < rest[j].Noun })
		fmt.Fprintln(w, "\nOther:")
		for _, c := range rest {
			fmt.Fprintf(w, "  %-24s %s\n", c.name(), c.Summary)
		}
	}
	fmt.Fprintln(w, "\nOutput is JSON when stdout is not a terminal. Exit codes: 0 ok, 1 internal, 2 usage,")
	fmt.Fprintln(w, "3 not found, 4 auth, 5 invalid/conflict, 6 daemon/core unavailable, 7 unsupported, 10 dry-run ok.")
	fmt.Fprintln(w, "`linker schema` describes every command as JSON.")
}
