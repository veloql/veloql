package tui

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neovim/go-client/msgpack"
	nvim "github.com/neovim/go-client/nvim"
)

// The decoder's schema is the pinned Neovim's own: every event VeloQL draws
// has the parameters api_info() lists, in order. A Neovim bump that changes one
// fails here first.
func TestRedrawSchemaMatchesThisNeovim(t *testing.T) {
	binary := os.Getenv("VELOQL_NVIM")
	if binary == "" {
		matches, _ := filepath.Glob("../../.cache/neovim/nvim-*/bin/nvim")
		if len(matches) == 0 {
			t.Skip("provision Neovim with make setup-editor")
		}
		binary = matches[0]
	}
	script := filepath.Join(t.TempDir(), "events.lua")
	if err := os.WriteFile(script, []byte(`local out={}
for _,e in ipairs(vim.fn.api_info().ui_events) do
 local types={} for _,p in ipairs(e.parameters) do types[#types+1]=p[1] end
 out[e.name]=types
end
io.stdout:write(vim.json.encode(out))`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(binary, "--clean", "--headless", "-l", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	var events map[string][]string
	if err := json.Unmarshal(out, &events); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for name, schema := range redrawSchema {
		want, ok := events[name]
		if !ok {
			t.Errorf("this Neovim sends no %s", name)
			continue
		}
		var got []string
		for _, p := range schema.params {
			got = append(got, redrawParamNames[p])
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: the decoder reads %v, this Neovim sends %v", name, got, want)
		}
	}
}

// An event that does not match the schema is reported and not drawn, and the
// events after it in the same notification still decode and draw.
func TestRedrawDecoderFailsLoudlyOnMismatch(t *testing.T) {
	var buf bytes.Buffer
	enc := msgpack.NewEncoder(&buf)
	for _, event := range []interface{}{
		[]interface{}{"grid_resize", []interface{}{2, 4, 1, 0, 0, 0, 0, 0, 0, 0}},
		[]interface{}{"grid_resize", []interface{}{3, 4, 1}},
		[]interface{}{"grid_line", []interface{}{"3", 0, 0, []interface{}{[]interface{}{"x", 0}}, false}},
		[]interface{}{"win_external_pos", []interface{}{3, 7}},
		[]interface{}{"hl_attr_define", []interface{}{4, map[string]interface{}{"bold": 1}, map[string]interface{}{}, []interface{}{}}},
		[]interface{}{"some_future_event", []interface{}{map[string]interface{}{"a": []interface{}{1, 2}}}},
		[]interface{}{"grid_line", []interface{}{3, 0, 0, []interface{}{[]interface{}{"o", 0, 2}, []interface{}{"k"}}, false}},
		[]interface{}{"win_external_pos", []interface{}{3, nvim.Window(1000)}},
		[]interface{}{"flush", []interface{}{}},
	} {
		if err := enc.Encode(event); err != nil {
			t.Fatal(err)
		}
	}
	dec := msgpack.NewDecoder(&buf)
	var events []redrawEvent
	for i := 0; i < 9; i++ {
		var e redrawEvent
		if err := dec.Decode(&e); err != nil {
			t.Fatalf("event %d: %v", i, err)
		}
		events = append(events, e)
	}
	var failed []string
	for _, e := range events {
		if e.err != nil {
			failed = append(failed, e.err.Error())
		}
	}
	want := []string{
		"redraw grid_resize: has 10 parameters, this Neovim sends 3",
		"redraw grid_line: parameter 0 is a String, not an Integer",
		"redraw win_external_pos: parameter 1: msgpack: cannot convert Int to nvim.Window",
		"redraw hl_attr_define: attribute bold is a Int, not a Boolean",
	}
	if strings.Join(failed, "\n") != strings.Join(want, "\n") {
		t.Fatalf("decode errors:\n%s\nwant:\n%s", strings.Join(failed, "\n"), strings.Join(want, "\n"))
	}
	if events[5].kind != redrawIgnored || events[5].err != nil {
		t.Fatalf("an event VeloQL does not draw is skipped quietly: %+v", events[5])
	}

	p := newReplayEditor()
	p.failures = make(chan string, 8)
	p.redraw(events)
	close(p.failures)
	var reported []string
	for message := range p.failures {
		reported = append(reported, message)
	}
	if len(reported) != len(want) {
		t.Fatalf("reported %q; want each mismatch", reported)
	}
	for i := range want {
		if !strings.HasSuffix(reported[i], want[i]) {
			t.Fatalf("reported %q; want %q", reported[i], want[i])
		}
	}
	frame := p.snapshotFrame()
	if _, ok := frame.grids[2]; ok {
		t.Fatal("a mismatched grid_resize was applied")
	}
	if g := frame.grids[3]; g.cells == nil || strings.TrimRight(rowText(g, 0), " ") != "ook" || g.win != 1000 {
		t.Fatalf("the matching events after a mismatch: row %q, window %d", rowText(g, 0), g.win)
	}
}
