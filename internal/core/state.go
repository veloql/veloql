package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

// Workspace owns its tab order and selected tab independently of other workspaces.
type Workspace struct {
	Environment string `json:"environment,omitempty"`
	ID          string `json:"id,omitempty"`
	Name        string `json:"name"`
	Tabs        []Tab  `json:"tabs"`
	Active      int    `json:"active"`
}

type Tab struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	// Host is the host's runtime state for the tab (its request layout).
	// The store keeps it with the tab when tabs move and never reads it.
	Host any `json:"-"`
	// Request is the tab's saved request metadata as loaded, for the host to
	// restore; on save the host's EncodeRequest supplies it from Host.
	Request json.RawMessage `json:"-"`
}

// EncodeRequest turns a tab's Host state into the request metadata saved with
// it (nil: none). The host sets it once; with no host state the loaded
// metadata is saved again unchanged.
var EncodeRequest func(host any) (json.RawMessage, error)

type tabJSON struct {
	Name    string          `json:"name"`
	ID      string          `json:"id,omitempty"`
	Request json.RawMessage `json:"request,omitempty"`
}

func (t Tab) MarshalJSON() ([]byte, error) {
	request := t.Request
	if t.Host != nil && EncodeRequest != nil {
		encoded, err := EncodeRequest(t.Host)
		if err != nil {
			return nil, err
		}
		request = encoded
	}
	return json.Marshal(tabJSON{t.Name, t.ID, request})
}

func (t *Tab) UnmarshalJSON(data []byte) error {
	var value tabJSON
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	t.Name, t.ID, t.Request = value.Name, value.ID, value.Request
	if string(t.Request) == "null" {
		t.Request = nil
	}
	return nil
}

type State struct {
	// Fresh: the session file did not exist yet (store.Load); the launcher
	// offers the tour. It is never saved.
	Fresh              bool        `json:"-"`
	EnvironmentPreview bool        `json:"environment_preview,omitempty"`
	UI                 *SavedUI    `json:"ui,omitempty"`
	VimMode            bool        `json:"vim_mode,omitempty"`
	Workspaces         []Workspace `json:"workspaces"`
	Active             int         `json:"active"`
}

func DefaultState() State {
	return State{Workspaces: []Workspace{{Name: "Local", Tabs: []Tab{{Name: "Query 1"}}}}}
}

func (s State) Validate() error {
	if len(s.Workspaces) == 0 || s.Active < 0 || s.Active >= len(s.Workspaces) {
		return fmt.Errorf("invalid workspace selection")
	}
	for _, w := range s.Workspaces {
		if strings.TrimSpace(w.Name) == "" || len(w.Tabs) == 0 || w.Active < 0 || w.Active >= len(w.Tabs) {
			return fmt.Errorf("invalid workspace %q", w.Name)
		}
		for _, t := range w.Tabs {
			if strings.TrimSpace(t.Name) == "" {
				return fmt.Errorf("empty tab name in workspace %q", w.Name)
			}
		}
	}
	return nil
}

// SavedUI is the layout a session restores: sidebar width, scroll offsets,
// which navigation list had focus and the focused control's name.
type SavedUI struct {
	SidebarSize, WorkspaceOffset, TabOffset int
	TabsFocused                             bool
	ContentFocus                            string
}

// CleanName is a name as entered, without control characters and surrounding
// space. Workspace, tab and environment names are compared in this form.
func CleanName(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}
