package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	ed "github.com/veloql/veloql/internal/editor"
	"os"
	"os/exec"
	"path/filepath"
)

// EnableEditors attaches the existing native editors to the normal launcher.
// Documents live beside the session; only missing documents are initialized.
func (m *Model) EnableEditors(root string) error {
	if err := m.StartEditors(root); err != nil {
		return err
	}
	m.deferUntilStarted = false
	return m.waitEditorStarted()
}

// StartEditors is EnableEditors without waiting for Neovim: the model can
// draw its first frame at once, and its first editor call waits for the
// start. A start that fails later ends the program (EditorStartError).
func (m *Model) StartEditors(root string) error {
	m.composerEnabled = true
	launch, err := prepareEditorRuntime(root, m.State.VimMode)
	if err != nil {
		return err
	}
	if err := m.startNeovim(launch.binary, launch.profile, launch.root, launch.env); err != nil {
		return err
	}
	m.deferUntilStarted = true
	return nil
}

// editorLaunch is everything needed to start the controlled Neovim.
type editorLaunch struct {
	binary, profile, root string
	env                   []string
}

// prepareEditorRuntime locates Neovim and the optional language service,
// writes the profile and their configuration under root, and returns the
// launch parameters. Formatting is the host's (internal/gql).
func prepareEditorRuntime(root string, vimMode bool) (editorLaunch, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return editorLaunch{}, err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return editorLaunch{}, err
	}
	repo, err := os.Getwd()
	if err != nil {
		return editorLaunch{}, err
	}
	cache := os.Getenv("VELOQL_EDITOR_RUNTIME")
	if cache == "" {
		cache = editorRuntimeCache(repo)
	}
	cache, err = filepath.Abs(cache)
	if err != nil {
		return editorLaunch{}, err
	}
	binary, err := editorBinary(cache)
	if err != nil {
		return editorLaunch{}, err
	}
	if binary == "" {
		return editorLaunch{}, fmt.Errorf("Neovim editor runtime is missing: run make setup-editor in the checkout, or set VELOQL_NVIM to Neovim 0.12+")
	}
	runtimeDir := filepath.Join(root, "editor-runtime")
	if err := os.MkdirAll(runtimeDir, 0700); err != nil {
		return editorLaunch{}, err
	}
	// A file whose content is unchanged keeps its time: the profile keeps each
	// module's bytecode for as long as its source's size and time match.
	for name, data := range ed.ProfileFiles() {
		path := filepath.Join(runtimeDir, filepath.FromSlash(name))
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return editorLaunch{}, err
		}
		if err := atomicWriteFile(path, data); err != nil {
			return editorLaunch{}, err
		}
	}
	config := map[string]interface{}{"documents": "workspaces/**/*.graphql"}
	if _, err := os.Stat(filepath.Join(root, "schema.graphql")); err == nil {
		config["schema"] = "schema.graphql"
	}
	configJSON, _ := json.Marshal(config)
	if err := createEditorDocument(filepath.Join(root, ".graphqlrc.json"), string(configJSON)); err != nil {
		return editorLaunch{}, err
	}
	mode := "nonmodal"
	if vimMode {
		mode = "modal"
	}
	// The GraphQL language service runs in the host (internal/gql); a schema
	// that is missing or does not load leaves completion empty, never editing.
	env := []string{"VELOQL_EDITOR_ROOT=" + root, "VELOQL_EDITING=" + mode, "VELOQL_EDITOR_LSP=builtin"}
	return editorLaunch{binary: binary, profile: filepath.Join(runtimeDir, "init.lua"), root: root, env: env}, nil
}

// editorBinary is the Neovim to run: VELOQL_NVIM when set (a development
// override), else the one a release build embeds, unpacked once into the user
// cache, else a checkout's make setup-editor or PATH.
func editorBinary(cache string) (string, error) {
	if os.Getenv("VELOQL_NVIM") == "" && ed.HasBundledNeovim() {
		userCache, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		binary, err := ed.BundledNeovim(filepath.Join(userCache, "veloql"))
		if err != nil {
			return "", fmt.Errorf("unpack the embedded Neovim: %w", err)
		}
		return binary, nil
	}
	return editorExecutable("VELOQL_NVIM", cache, "nvim-*/bin/nvim", "nvim"), nil
}

func editorExecutable(env, cache, pattern, command string) string {
	if value := os.Getenv(env); value != "" {
		path, _ := exec.LookPath(value)
		return path
	}
	matches, _ := filepath.Glob(filepath.Join(cache, pattern))
	for i := len(matches) - 1; i >= 0; i-- {
		if path, err := exec.LookPath(matches[i]); err == nil {
			return path
		}
	}
	path, _ := exec.LookPath(command)
	return path
}

// Reuse earlier installations without moving binaries or saved demo workspaces.
func editorRuntimeCache(repo string) string {
	current := filepath.Join(repo, ".cache", "neovim")
	if _, err := os.Stat(current); err == nil {
		return current
	}
	legacy := filepath.Join(repo, ".cache", "prototype-neovim")
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	return current
}
