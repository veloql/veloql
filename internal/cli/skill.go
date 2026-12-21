package cli

import (
	"fmt"

	"github.com/veloql/veloql/skills"
)

// skillInstall is how the skill is installed: the Agent Skills installer
// (github.com/vercel-labs/skills), which knows each agent's skills
// directory. VeloQL does not install skills itself (docs/decisions.md).
const skillInstall = "npx skills add veloql/veloql --skill veloql"

// runSkill prints the skill this binary carries, which matches its commands.
func runSkill(e *env, args []string) int {
	fs := newFlags(e, "skill", "", nil)
	fs.Usage = func() {
		fmt.Fprintf(e.stderr, "Usage: veloql skill\n\nPrint the agent skill for this CLI (skills/veloql/SKILL.md).\n\nInstall it for your agents with the Agent Skills installer:\n  %s           # this project; -g for every project, -a AGENT to pick agents\n", skillInstall)
	}
	positional, code, ok := parse(fs, args)
	if !ok {
		return code
	}
	if len(positional) > 0 {
		return e.failf(exitUsage, "skill takes no arguments; to install it run: %s", skillInstall)
	}
	fmt.Fprint(e.stdout, skills.VeloQL)
	return exitOK
}
