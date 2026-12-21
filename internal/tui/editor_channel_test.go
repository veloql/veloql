package tui

import "testing"

// Once the host closes Neovim's channel (quitting), anything that still
// notifies the host must drop the message, not raise: an error raised while
// Neovim's exit waits for its language clients opened a More prompt, and
// Neovim never exited until the host killed it 10 s later.
func TestEditorNotificationsSurviveAClosedChannel(t *testing.T) {
	m := editorUsabilityFixture(t)
	var failures []string
	editorLua(t, m, `
local channel=vim.g.veloql_channel
vim.g.veloql_channel=99999 -- a channel that does not exist, as after the host closed it
local failures={}
-- In order: the release must follow the capture, or the hold outlives the
-- test on a shared Neovim and later keys bounce instead of being typed.
for _,step in ipairs({
  {'publish',function() _G.veloql_publish() end},
  {'capture',function() _G.veloql_capture_start('space') end},
  {'release',function() _G.veloql_release_capture() end},
}) do
  local ok,err=pcall(step[2])
  if not ok then failures[#failures+1]=step[1]..': '..tostring(err) end
end
_G.veloql_release_capture() -- even if a step failed
vim.g.veloql_channel=channel
return failures`, &failures)
	if len(failures) > 0 {
		t.Fatalf("notifying a closed channel raised: %v", failures)
	}
}
