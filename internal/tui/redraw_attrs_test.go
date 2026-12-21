package tui

import (
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

func attrCell(t *testing.T, attrs map[string]interface{}) uv.Cell {
	t.Helper()
	p := newReplayEditor()
	p.redrawGeneric([][]interface{}{
		{"default_colors_set", []interface{}{int64(0xffffff), int64(0x000000)}},
		{"hl_attr_define", []interface{}{int64(7), attrs, map[string]interface{}{}, []interface{}{}}},
		{"grid_resize", []interface{}{int64(1), int64(4), int64(1)}},
		{"grid_line", []interface{}{int64(1), int64(0), int64(0), []interface{}{[]interface{}{"x", int64(7)}}}},
		{"flush"},
	})
	cell := p.snapshotFrame().grids[1].cells.CellAt(0, 0)
	if cell == nil {
		t.Fatal("no cell")
	}
	return *cell
}

// Neovim highlight attributes the terminal can show must survive the redraw
// decoder. Undercurl used to collapse into a plain underline, and
// strikethrough and the special (underline) color were dropped.
func TestRedrawDecoderMapsUnderlineStrikethroughAndSpecial(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]uv.Underline{
		"underline":   uv.UnderlineSingle,
		"undercurl":   uv.UnderlineCurly,
		"underdouble": uv.UnderlineDouble,
		"underdotted": uv.UnderlineDotted,
		"underdashed": uv.UnderlineDashed,
	} {
		if got := attrCell(t, map[string]interface{}{name: true}).Style.Underline; got != want {
			t.Errorf("%s: underline style %v, want %v", name, got, want)
		}
	}
	if attrCell(t, map[string]interface{}{"strikethrough": true}).Style.Attrs&uv.AttrStrikethrough == 0 {
		t.Error("strikethrough dropped")
	}
	special := attrCell(t, map[string]interface{}{"undercurl": true, "special": int64(0xff0000)}).Style
	if special.UnderlineColor == nil {
		t.Fatal("special color dropped")
	}
	if r, g, b, _ := special.UnderlineColor.RGBA(); r>>8 != 0xff || g != 0 || b != 0 {
		t.Errorf("special color %v, want red underline color", special.UnderlineColor)
	}
	if attrCell(t, map[string]interface{}{"bold": true, "italic": true}).Style.Attrs != uv.AttrBold|uv.AttrItalic {
		t.Error("bold and italic regressed")
	}
	plain := attrCell(t, map[string]interface{}{}).Style
	if plain.Underline != uv.UnderlineNone || plain.Attrs != 0 || plain.UnderlineColor != nil {
		t.Errorf("plain highlight gained attributes: %+v", plain)
	}
}
