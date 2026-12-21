package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/veloql/veloql/internal/gql"
)

func runFormat(e *env, args []string) int {
	fs := newFlags(e, "fmt", "", nil)
	var lang string
	var write bool
	fs.StringVar(&lang, "lang", "", "graphql, json or jsonc (default: from the file extension; graphql for stdin)")
	fs.BoolVar(&write, "w", false, "write the result back to each FILE instead of printing it")
	files, code, ok := parse(fs, args)
	if !ok {
		return code
	}
	ext := ""
	switch strings.ToLower(lang) {
	case "":
	case "graphql", "gql":
		ext = ".graphql"
	case "json":
		ext = ".json"
	case "jsonc":
		ext = ".jsonc"
	default:
		return e.failf(exitUsage, "--lang must be graphql, json or jsonc")
	}
	if len(files) == 0 {
		if write {
			return e.failf(exitUsage, "-w needs a FILE")
		}
		data, err := io.ReadAll(e.stdin)
		if err != nil {
			return e.failf(exitUsage, "%v", err)
		}
		if ext == "" {
			ext = ".graphql"
		}
		out, err := gql.Format("stdin"+ext, string(data))
		if err != nil {
			return e.failf(exitFailed, "stdin: %v", formatError(err))
		}
		fmt.Fprint(e.stdout, withNewline(out))
		return exitOK
	}
	status := exitOK
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			status = max(status, e.failf(exitUsage, "%v", err))
			continue
		}
		name := file
		if ext != "" {
			name = strings.TrimSuffix(file, filepath.Ext(file)) + ext
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".graphql", ".gql", ".json", ".jsonc":
		default:
			status = max(status, e.failf(exitUsage, "%s: give --lang for a file without a .graphql, .json or .jsonc extension", file))
			continue
		}
		out, err := gql.Format(name, string(data))
		if err != nil {
			status = max(status, e.failf(exitFailed, "%s: %v", file, formatError(err)))
			continue
		}
		if !write {
			fmt.Fprint(e.stdout, withNewline(out))
			continue
		}
		if out != string(data) {
			// Keep the file's own mode; an atomic replacement would reset it.
			info, err := os.Stat(file)
			if err == nil {
				err = os.WriteFile(file, []byte(out), info.Mode().Perm())
			}
			if err != nil {
				status = max(status, e.failf(exitUsage, "%v", err))
			}
		}
	}
	return status
}

func formatError(err error) error {
	if errors.Is(err, gql.ErrUnchanged) {
		return fmt.Errorf("does not parse, so it was not formatted")
	}
	return err
}

// withNewline ends printed output with a newline; files keep their own end.
func withNewline(s string) string {
	if s != "" && !strings.HasSuffix(s, "\n") {
		return s + "\n"
	}
	return s
}
