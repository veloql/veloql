package tui

import (
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
)

func TestEditorFooterUsesPaneWidth(t *testing.T) {
	t.Parallel()
	for _, width := range []int{14, 20, 38, 58, 90} {
		for _, text := range []string{"                                        1,1           Top ", "-- INSERT --                            99,2-4        50% ", "                               123456789,123456789    Bot ", "a very long native error message that must remain inside this pane"} {
			got, _ := editorFooter(surface(colors.foreground, colors.background).Render(text), width, false, 0)
			if ansi.StringWidth(got) != width || strings.Contains(got, "\n") {
				t.Fatalf("width=%d footer escaped: %q", width, got)
			}
			if strings.HasSuffix(strings.TrimSpace(text), "Top") && !strings.HasSuffix(ansi.Strip(got), "Top ") {
				t.Fatalf("ruler not right anchored: %q", got)
			}
		}
	}
}
func TestEditorCommandFooterScrollsCursorIntoPane(t *testing.T) {
	t.Parallel()
	text := "/" + strings.Repeat("界", 30)
	got, offset := editorFooter(text, 14, true, 61)
	if ansi.StringWidth(got) != 14 || 61-offset != 13 {
		t.Fatalf("command cursor escaped: text=%q offset=%d", got, offset)
	}
}
func TestEditorGridClipsWideCellsToDestination(t *testing.T) {
	t.Parallel()
	source := uv.NewScreenBuffer(4, 1)
	source.SetCell(0, 0, &uv.Cell{Content: "A", Width: 1})
	source.SetCell(1, 0, &uv.Cell{Content: "B", Width: 1})
	source.SetCell(2, 0, &uv.Cell{Content: "界", Width: 2})
	frame := editorGridFrame{cells: &source, width: 4, height: 1}
	dest := uv.NewScreenBuffer(6, 1)
	for x := 0; x < 6; x++ {
		dest.SetCell(x, 0, &uv.Cell{Content: "X", Width: 1})
	}
	frame.draw(dest, uv.Rect(1, 0, 3, 1))
	if dest.CellAt(0, 0).Content != "X" || dest.CellAt(4, 0).Content != "X" || dest.CellAt(5, 0).Content != "X" || dest.CellAt(3, 0).Content != " " {
		t.Fatal("wide content escaped its shrinking viewport")
	}
}
