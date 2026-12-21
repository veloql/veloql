// Package cli is VeloQL's command-line surface for scripts and agents
// (docs/spec.md, Command line). It reads the same session, documents,
// environments and schema cache as the TUI, starts no Neovim and draws
// nothing: output is text or, with --json, one JSON value. It never writes
// the session or a tab's documents, so it is safe beside a running TUI.
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
)

// Version is the release tag without its "v" (make release sets it with
// -ldflags -X). Unset, it falls back to the module version of a go install,
// then to "dev".
var Version = ""

// CurrentVersion is the version this binary reports.
func CurrentVersion() string {
	if Version != "" {
		return strings.TrimPrefix(Version, "v")
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "dev"
}

// Exit codes, the same for every command.
const (
	exitOK     = 0 // done; for send and check, the request or document is good
	exitFailed = 1 // the request failed (transport, HTTP status, GraphQL errors) or check found problems
	exitUsage  = 2 // bad arguments, an unknown target, or input that cannot be resolved
)

type command struct {
	name, args, summary string
	run                 func(*env, []string) int
}

var commands []command

func init() {
	commands = []command{
		{"list", "[--json]", "List workspaces, tabs and environment names", runList},
		{"show", "TARGET [--resolved] [--json]", "Print a tab's request: endpoint, operation, Query, Variables, Headers", runShow},
		{"send", "[TARGET] [request flags] [--json]", "Send a saved tab's request, or an ad hoc one, and print the response", runSend},
		{"schema", "[TARGET] [--type NAME] [--refresh] [--json]", "Print the endpoint's schema as SDL, or one type", runSchema},
		{"check", "[TARGET] [request flags] [--json]", "Validate a request's Query, Variables and Headers against the schema", runCheck},
		{"fmt", "[FILE...] [--lang graphql|json|jsonc] [-w]", "Format GraphQL or JSON with VeloQL's formatter", runFormat},
		{"skill", "", "Print the agent skill for this CLI; install it with npx skills add veloql/veloql", runSkill},
		{"version", "", "Print VeloQL's version", runVersion},
		{"help", "[COMMAND]", "Show help", runHelp},
	}
}

// IsCommand reports whether name is a CLI command, so the binary can tell a
// command from the TUI's own flags.
func IsCommand(name string) bool {
	for _, c := range commands {
		if c.name == name {
			return true
		}
	}
	return false
}

// Main runs one command: args[0] is its name. It returns the exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	e := &env{stdin: stdin, stdout: stdout, stderr: stderr}
	for _, c := range commands {
		if len(args) > 0 && c.name == args[0] {
			return c.run(e, args[1:])
		}
	}
	usage(stderr)
	return exitUsage
}

// Usage prints the command summary, for the binary's -h as well.
func Usage(w io.Writer) { usage(w) }

func usage(w io.Writer) {
	fmt.Fprintln(w, "Usage:\n  veloql [--state FILE]            open the terminal UI\n  veloql COMMAND [ARGS]             run one command and exit\n\nCommands:")
	for _, c := range commands {
		fmt.Fprintf(w, "  %-8s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w, "\nTARGET is WORKSPACE/TAB (names or ids, as veloql list prints them), or a tab\nname that is unique across workspaces. Run veloql help COMMAND for its flags.\nExit codes: 0 ok, 1 request failed or check found problems, 2 usage or input error.")
}

func runVersion(e *env, args []string) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() > 0 {
		return e.failf(exitUsage, "version takes no arguments")
	}
	fmt.Fprintln(e.stdout, "veloql", CurrentVersion())
	return exitOK
}

func runHelp(e *env, args []string) int {
	if len(args) == 0 {
		usage(e.stdout)
		return exitOK
	}
	for _, c := range commands {
		if c.name == args[0] {
			return c.run(e, []string{"-h"})
		}
	}
	fmt.Fprintf(e.stderr, "veloql: unknown command %q\n", args[0])
	return exitUsage
}

// env is one command's streams.
type env struct {
	stdin          io.Reader
	stdout, stderr io.Writer
}

// failf reports an error on stderr and returns code.
func (e *env) failf(code int, format string, a ...any) int {
	fmt.Fprintf(e.stderr, "veloql: "+format+"\n", a...)
	return code
}

func (e *env) printJSON(v any) {
	encoder := json.NewEncoder(e.stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(v)
}

// common are the flags every session command has.
type common struct {
	state string
	json  bool
}

func newFlags(e *env, name, args string, c *common) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	fs.Usage = func() {
		for _, cmd := range commands {
			if cmd.name == name {
				fmt.Fprintf(e.stderr, "Usage: veloql %s %s\n\n%s.\n\nFlags:\n", name, cmd.args, cmd.summary)
			}
		}
		fs.PrintDefaults()
	}
	if c != nil {
		fs.StringVar(&c.state, "state", "", "session file (default: user config directory/veloql/session.json)")
		fs.BoolVar(&c.json, "json", false, "print one JSON value instead of text")
	}
	return fs
}

// parse parses flags placed before, between or after positional arguments,
// which flag.Parse alone stops at.
func parse(fs *flag.FlagSet, args []string) ([]string, int, bool) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, exitOK, false
			}
			return nil, exitUsage, false
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, exitOK, true
		}
		if args[0] == "--" {
			return append(positional, args[1:]...), exitOK, true
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

// statePath is the session file: --state, or the TUI's default.
func statePath(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "veloql", "session.json"), nil
}

// repeated is a flag that may be given more than once.
type repeated []string

func (r *repeated) String() string     { return strings.Join(*r, ", ") }
func (r *repeated) Set(v string) error { *r = append(*r, v); return nil }
