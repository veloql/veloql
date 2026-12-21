package main

import (
	"flag"
	"fmt"
	veloql "github.com/veloql/veloql"
	"os"
	"path/filepath"

	"github.com/veloql/veloql/internal/cli"
	"github.com/veloql/veloql/internal/tui"
)

func main() {
	// A command name first runs the CLI (internal/cli): no terminal, no
	// Neovim. Anything else, flags included, opens the TUI.
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		os.Args[1] = "version"
	}
	if len(os.Args) > 1 && cli.IsCommand(os.Args[1]) {
		os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "veloql:", err)
		os.Exit(1)
	}
}

func run() error {
	stopProfile, err := profile()
	defer stopProfile()
	if err != nil {
		return err
	}
	statePath := flag.String("state", "", "session file (default: user config directory/veloql/session.json)")
	licenses := flag.Bool("licenses", false, "print the license notices of VeloQL and the software it contains")
	flag.Usage = func() {
		cli.Usage(flag.CommandLine.Output())
		fmt.Fprintln(flag.CommandLine.Output(), "\nTUI flags:")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() > 0 {
		return fmt.Errorf("unknown command %q; veloql help lists the commands", flag.Arg(0))
	}
	if *licenses {
		fmt.Print("VeloQL is licensed under the Apache License, Version 2.0.\n\n", veloql.Notice, "\n", veloql.ThirdPartyNotices)
		return nil
	}
	if *statePath == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		*statePath = filepath.Join(dir, "veloql", "session.json")
	}
	state, err := tui.Load(*statePath)
	if err != nil {
		return fmt.Errorf("load session: %w", err)
	}
	m := tui.New(state)
	if state.Fresh {
		m.OfferTour()
	}
	// Neovim starts while the first frame is drawn; the first editor call
	// waits for it (docs/spec.md, "Normal launcher and response empty state").
	if err := m.StartEditors(filepath.Dir(*statePath)); err != nil {
		return fmt.Errorf("start editors: %w", err)
	}
	defer m.CloseNeovimEditor()
	if err := m.EnableSessionPersistence(*statePath); err != nil {
		return fmt.Errorf("save session: %w", err)
	}
	program, err := tui.NewTerminalProgram(m, os.Stdin, os.Stdout)
	if err != nil {
		return err
	}
	_, err = program.Run()
	if startErr := m.EditorStartError(); startErr != nil {
		return fmt.Errorf("start editors: %w", startErr)
	}
	// One shutdown path: the deferred close above only covers early returns.
	if shutdownErr := m.Shutdown(); shutdownErr != nil {
		return fmt.Errorf("save session: %w", shutdownErr)
	}
	return err
}
