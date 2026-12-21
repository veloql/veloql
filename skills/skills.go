// Package skills holds the agent skills VeloQL ships, embedded so the
// binary can print or install them (veloql skill).
package skills

import _ "embed"

// VeloQL is the skill for the veloql CLI: skills/veloql/SKILL.md.
//
//go:embed veloql/SKILL.md
var VeloQL string
