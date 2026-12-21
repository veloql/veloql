package tui

import "github.com/veloql/veloql/schema"

// Schemas are immutable. Share them only while a resident request owns the key;
// the existing disk cache supplies cold requests after the last owner evicts.
type residentSchemas map[string]*schema.Schema

func (m *Model) releaseSchema(key string) {
	if p := m.neovimEditor; p != nil {
		for owner := range p.lifecycle.owners {
			if c := owner.composer; c != nil && c.key == key && c.schema != nil {
				return
			}
		}
	}
	delete(m.schemas, key)
}
