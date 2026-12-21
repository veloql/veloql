package main

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	veloql "github.com/veloql/veloql"
)

// THIRD_PARTY_NOTICES names every module a release binary links, at the
// version it links, on every release platform. A dependency change updates
// the file in the same commit.
func TestThirdPartyNoticesNameEveryLinkedModule(t *testing.T) {
	for _, target := range []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64"} {
		goos, goarch, _ := strings.Cut(target, "/")
		// -e: a checkout without the Neovim bundles (build outputs) still lists its modules.
		cmd := exec.Command("go", "list", "-e", "-tags", "veloql_release", "-deps", "-f", "{{with .Module}}{{.Path}} {{.Version}}{{end}}", ".")
		cmd.Env = append(cmd.Environ(), "GOOS="+goos, "GOARCH="+goarch)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		for _, module := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			module = strings.TrimSpace(module)
			if module == "" || module == "github.com/veloql/veloql" {
				continue
			}
			if !strings.Contains(veloql.ThirdPartyNotices, "\n"+module+"\n") && !strings.Contains(veloql.ThirdPartyNotices, "\n"+module+" (") {
				t.Errorf("%s: THIRD_PARTY_NOTICES does not list %s", target, module)
			}
		}
	}
}

// scripts/legal describes the Neovim scripts/nvim-bundle embeds, so a Neovim
// bump updates both and regenerates THIRD_PARTY_NOTICES (make notices).
func TestThirdPartyNoticesDescribeTheEmbeddedNeovim(t *testing.T) {
	version := regexp.MustCompile(`(?m)^\s*(?:const )?(?:version|neovimVersion)\s*=\s*"(v[0-9.]+)"`)
	read := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		m := version.FindStringSubmatch(string(data))
		if m == nil {
			t.Fatalf("%s names no Neovim version", path)
		}
		return m[1]
	}
	bundled, described := read("../../scripts/nvim-bundle/main.go"), read("../../scripts/legal/main.go")
	if bundled != described {
		t.Fatalf("scripts/nvim-bundle embeds Neovim %s; scripts/legal describes %s", bundled, described)
	}
	if !strings.Contains(veloql.ThirdPartyNotices, "\nNeovim "+bundled+" (") {
		t.Errorf("THIRD_PARTY_NOTICES does not describe Neovim %s; run make notices", bundled)
	}
	for _, want := range []string{"unibilium", "LibXDiff", "GNU Lesser General Public License, version 3", "GNU Lesser General Public License, version 2.1", "GNU General Public License, version 3", "neovim-" + bundled + "-source.tar.gz"} {
		if !strings.Contains(veloql.ThirdPartyNotices, want) {
			t.Errorf("THIRD_PARTY_NOTICES does not mention %q", want)
		}
	}
}
