package tui

import (
	"encoding/json"
	"os"
)

// Surface the defaults already applied by Send in existing and new documents.
// Preserve explicit values (including alternate casing) and incomplete edits.
func ensureRequestHeaderDefaults(path, method string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	headers, err := parseEditorHeaders(string(data))
	if err != nil {
		return nil
	}
	var values map[string]string
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	changed := false
	for name, value := range defaultRequestHeaders(method) {
		if _, exists := headers[name]; !exists {
			values[name] = value[0]
			changed = true
		}
	}
	if !changed {
		return nil
	}
	text, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(path, append(text, '\n'))
}
