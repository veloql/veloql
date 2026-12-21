package tui

import (
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/veloql/veloql/schema"
)

func wideComposerSchema(t testing.TB, count int) *schema.Schema {
	t.Helper()
	fields := make([]map[string]any, count)
	for i := range fields {
		fields[i] = map[string]any{"name": fmt.Sprintf("field%04d", i), "args": []any{}, "type": map[string]any{"kind": "SCALAR", "name": "String"}}
	}
	raw, err := json.Marshal(map[string]any{"data": map[string]any{"__schema": map[string]any{
		"queryType": map[string]any{"name": "Query"}, "types": []any{
			map[string]any{"kind": "OBJECT", "name": "Query", "fields": fields},
			map[string]any{"kind": "SCALAR", "name": "String"},
		}, "directives": []any{},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := schema.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWideComposerConstructionMemory(t *testing.T) {
	m := fixture()
	m.composerEnabled = true
	c := m.composer()
	c.schema = wideComposerSchema(t, 6000)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	m.composerDocument("query Audit { field0000 }", 1, 1, false)
	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("6000 fields: build=%s allocated=%d bytes", time.Since(start), allocated)
	if allocated > 64<<20 {
		t.Fatalf("wide Composer construction allocated %d bytes; budget is 64 MiB", allocated)
	}
	if c.tree == nil {
		t.Fatal("construction omitted the tree")
	}
	var lastOffset int
	fields := map[string]bool{}
	for _, node := range c.tree.AllNodes() {
		if row := composerRow(node); row != nil && row.Field != nil {
			fields[row.Field.Name] = true
			if row.Field.Name == "field5999" {
				lastOffset = node.YOffset()
			}
		}
	}
	for i := 0; i < 6000; i++ {
		if !fields[fmt.Sprintf("field%04d", i)] {
			t.Fatalf("construction omitted field %d", i)
		}
	}
	c.tree.SetYOffset(lastOffset)
	if row := composerRow(c.tree.NodeAtCurrentOffset()); row == nil || row.Field == nil || row.Field.Name != "field5999" {
		t.Fatal("last schema field is not keyboard-accessible")
	}
}

func TestCollapsedComposerDefersTreeUntilVisible(t *testing.T) {
	m := fixture()
	m.composerEnabled = true
	c := m.composer()
	c.schema = wideComposerSchema(t, 6000)
	c.collapsed = true
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	m.composerDocument("query Audit { field0000 }", 1, 1, false)
	runtime.ReadMemStats(&after)
	if c.tree != nil || after.TotalAlloc-before.TotalAlloc > 1<<20 {
		t.Fatalf("collapsed Composer eagerly built its tree: allocated=%d", after.TotalAlloc-before.TotalAlloc)
	}
	text := "query Changed { field5999 }"
	m.composerDocument(text, 1, 19, true)
	if c.tree != nil || c.document == nil || c.document.Text != text {
		t.Fatal("hidden updates did not preserve the current document")
	}
	c.collapsed = false
	m.layout()
	row := m.selectedComposerRow()
	if c.tree == nil || row == nil || row.Field == nil || row.Field.Name != "field5999" {
		t.Fatal("restored Composer did not reveal the latest source selection")
	}
}

func TestWideComposerNavigationMemory(t *testing.T) {
	m := fixture()
	m.composerEnabled = true
	c := m.composer()
	c.schema = wideComposerSchema(t, 6000)
	m.composerDocument("query Audit { field0000 }", 1, 1, false)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	for i := 0; i < 10; i++ {
		c.tree.Down()
		if c.tree.View() == "" {
			t.Fatal("navigation erased the viewport")
		}
	}
	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("10 navigation steps: time=%s allocated=%d", time.Since(start), allocated)
	if allocated > 16<<20 {
		t.Fatalf("navigation re-rendered offscreen rows: allocated=%d", allocated)
	}
	if row := composerRow(c.tree.NodeAtCurrentOffset()); row == nil || row.Field == nil || row.Field.Name != "field0009" {
		t.Fatal("navigation did not preserve row order")
	}
}
