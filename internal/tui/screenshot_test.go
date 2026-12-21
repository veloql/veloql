package tui

import (
	"encoding/json"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

// The website's screenshot (veloql.github.io): the real program and a real
// Neovim, a request sent to a local server that replays a recorded
// Countries API schema and response (testdata/screenshot), and the final
// screen written as SVG. Run it on request:
//
//	VELOQL_E2E=1 VELOQL_SCREENSHOT=$PWD/screenshot.svg go test -run '^TestScreenshot$' ./internal/tui
func TestScreenshot(t *testing.T) {
	out := os.Getenv("VELOQL_SCREENSHOT")
	if out == "" {
		t.Skip("VELOQL_SCREENSHOT names the SVG to write")
	}
	srv := screenshotServer(t)
	h := startJourney(t, screenshotState(), 132, 38)
	h.waitText("By continent")
	// The URL reads {{endpoint}} with the countries environment selected, so
	// the local server's address does not show.
	h.setEnvironments(`{
  // The public Countries API (countries.trevorblades.com), replayed locally.
  "countries": {
    "endpoint": "`+srv.URL+`/graphql",
  },
}`, "countries")
	h.endpoint("{{endpoint}}")
	h.editQuery("")
	h.paste(screenshotQuery)
	h.pane(paneInputs)
	h.waitModel("Variables focus", func(m *Model) bool { return m.focusedEditorPane() == "variables" })
	h.replaceAll("{\n  \"continent\": \"EU\"\n}")
	h.send(ctrlJ)
	h.waitText(`"countries": [`)
	h.pane(paneComposer)
	h.waitText("◧ countries")
	// Select countries and expand it: its ticked fields match the query, and
	// Info documents it.
	for i := 0; i < 3; i++ {
		h.send(down)
	}
	h.send(right)
	h.waitScreen("countries expanded", func(s *screen) bool { return s.has("■ code") })
	h.pane(paneQuery)
	h.waitModel("Query focus", func(m *Model) bool { return m.focusedEditorPane() == "query" })
	s := h.waitScreen("a settled screen", func(s *screen) bool { return s.has("200 · ") && s.has("■ code") })
	if err := os.WriteFile(out, []byte(screenSVG(s)), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s (%dx%d cells); glyphs: %v", out, s.width, s.height, screenGlyphs(s))
}

const screenshotQuery = `query CountriesByContinent($continent: String!) {
  countries(filter: { continent: { eq: $continent } }) {
    code
    name
    capital
    currency
    languages {
      name
    }
  }
}`

func screenshotState() *State {
	tabs := func(names ...string) []Tab {
		var t []Tab
		for _, n := range names {
			t = append(t, Tab{Name: n})
		}
		return t
	}
	return &State{Workspaces: []Workspace{
		{Name: "Countries", Tabs: tabs("By continent", "Country", "Languages")},
		{Name: "Storefront", Tabs: tabs("Products", "Cart", "Checkout")},
		{Name: "Payments", Tabs: tabs("Invoices", "Refunds")},
		{Name: "Search", Tabs: tabs("Suggest")},
	}}
}

// screenshotServer answers VeloQL's capability probe with no optional
// introspection fields, introspection with the recorded schema, and any
// other operation with the recorded response.
func screenshotServer(t *testing.T) *httptest.Server {
	t.Helper()
	schema, err := os.ReadFile("testdata/screenshot/countries-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	response, err := os.ReadFile("testdata/screenshot/countries-eu.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			OperationName string `json:"operationName"`
		}
		_ = json.Unmarshal(body, &req)
		w.Header().Set("Content-Type", "application/json")
		switch req.OperationName {
		case "VeloqlCapabilities":
			w.Write([]byte(`{"data":{"type":{"fields":[]},"input":{"fields":[]},"field":{"fields":[]},"directive":{"fields":[]},"schema":{"fields":[]}}}`))
		case "IntrospectionQuery":
			w.Write(schema)
		default:
			w.Write(response)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The SVG cell grid, in pixels.
const (
	svgCellW   = 9.0
	svgCellH   = 19.0
	svgFont    = 15.0
	svgDefault = "#1b1b1f" // a cell with no background; VeloQL paints every cell
)

// screenSVG draws the screen's cells: background runs as rectangles, block
// and box-drawing glyphs as shapes (many fonts lack the Symbols for Legacy
// Computing that borders use), and text runs stretched to the cell grid, so
// the result lines up in any monospace font.
func screenSVG(s *screen) string {
	var b strings.Builder
	w, h := float64(s.width)*svgCellW, float64(s.height)*svgCellH
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %g %g" width="%g" height="%g" role="img" aria-label="VeloQL with a Countries API request: workspaces, Composer, Query, Variables and the JSON response">`, w, h, w, h)
	fmt.Fprintf(&b, `<style>text{font-family:"JetBrains Mono","SF Mono",ui-monospace,Menlo,Consolas,"DejaVu Sans Mono",monospace;font-size:%gpx;white-space:pre}</style>`, svgFont)
	fmt.Fprintf(&b, `<rect width="%g" height="%g" fill="%s"/>`, w, h, svgDefault)
	for y := 0; y < s.height; y++ {
		top := float64(y) * svgCellH
		// Backgrounds.
		for x := 0; x < s.width; {
			c := s.buf.CellAt(x, y)
			bg := svgCellBg(c)
			n := 1
			for x+n < s.width && svgCellBg(s.buf.CellAt(x+n, y)) == bg {
				n++
			}
			if bg != svgDefault {
				fmt.Fprintf(&b, `<rect x="%g" y="%g" width="%g" height="%g" fill="%s"/>`, float64(x)*svgCellW, top, float64(n)*svgCellW, svgCellH, bg)
			}
			x += n
		}
		// Glyphs.
		for x := 0; x < s.width; {
			c := s.buf.CellAt(x, y)
			if c == nil || c.Width == 0 {
				x++
				continue
			}
			left := float64(x) * svgCellW
			if shape := glyphShape(c.Content, left, top, svgCellFg(c)); shape != "" {
				b.WriteString(shape)
				x++
				continue
			}
			if c.Content == " " || c.Content == "" {
				x++
				continue
			}
			// A run of one-cell text in one style.
			key := textKey(c)
			var run strings.Builder
			n := 0
			for x+n < s.width {
				d := s.buf.CellAt(x+n, y)
				if d == nil || d.Width != 1 || textKey(d) != key || glyphShape(d.Content, 0, 0, "") != "" || (c.Width != 1 && n > 0) {
					break
				}
				run.WriteString(d.Content)
				n++
				if c.Width != 1 {
					break
				}
			}
			cells := n
			if c.Width != 1 {
				run.Reset()
				run.WriteString(c.Content)
				cells, n = c.Width, c.Width
			}
			text := strings.TrimRight(run.String(), " ")
			if text != "" {
				width := float64(cells) * svgCellW
				if trimmed := cells - (len([]rune(run.String())) - len([]rune(text))); c.Width == 1 {
					width = float64(trimmed) * svgCellW
				}
				fmt.Fprintf(&b, `<text x="%g" y="%g" fill="%s"%s textLength="%g" lengthAdjust="spacingAndGlyphs">%s</text>`,
					left, top+svgCellH*0.74, svgCellFg(c), textAttrs(c), width, xmlEscape(text))
			}
			x += n
		}
	}
	b.WriteString("</svg>\n")
	return b.String()
}

func hexColor(c color.Color) string {
	r, g, bl, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, bl>>8)
}

func svgCellFg(c *uv.Cell) string {
	if c == nil {
		return "#d4d4d8"
	}
	fg, bg := c.Style.Fg, c.Style.Bg
	if c.Style.Attrs&uv.AttrReverse != 0 {
		fg = bg
	}
	if fg == nil {
		return "#d4d4d8"
	}
	return hexColor(fg)
}

func svgCellBg(c *uv.Cell) string {
	if c == nil {
		return svgDefault
	}
	bg := c.Style.Bg
	if c.Style.Attrs&uv.AttrReverse != 0 {
		bg = c.Style.Fg
	}
	if bg == nil {
		return svgDefault
	}
	return hexColor(bg)
}

func textKey(c *uv.Cell) string {
	return svgCellFg(c) + textAttrs(c)
}

func textAttrs(c *uv.Cell) string {
	var a []string
	if c.Style.Attrs&uv.AttrBold != 0 {
		a = append(a, `font-weight="700"`)
	}
	if c.Style.Attrs&uv.AttrItalic != 0 {
		a = append(a, `font-style="italic"`)
	}
	if c.Style.Attrs&uv.AttrFaint != 0 {
		a = append(a, `fill-opacity="0.6"`)
	}
	var deco []string
	if c.Style.Underline != 0 {
		deco = append(deco, "underline")
	}
	if c.Style.Attrs&uv.AttrStrikethrough != 0 {
		deco = append(deco, "line-through")
	}
	if len(deco) > 0 {
		a = append(a, `text-decoration="`+strings.Join(deco, " ")+`"`)
	}
	if len(a) == 0 {
		return ""
	}
	return " " + strings.Join(a, " ")
}

// glyphShape draws a block or box-drawing glyph filling its cell, or returns
// "" for anything else.
func glyphShape(content string, x, y float64, fill string) string {
	r := []rune(content)
	if len(r) != 1 {
		return ""
	}
	cw, ch := svgCellW, svgCellH
	rect := func(rx, ry, rw, rh float64) string {
		return fmt.Sprintf(`<rect x="%g" y="%g" width="%g" height="%g" fill="%s"/>`, x+rx, y+ry, rw, rh, fill)
	}
	e, v := cw/8, ch/8 // one eighth across, one eighth down
	switch r[0] {
	case '█':
		return rect(0, 0, cw, ch)
	case '▌':
		return rect(0, 0, cw/2, ch)
	case '▐':
		return rect(cw/2, 0, cw/2, ch)
	case '▀':
		return rect(0, 0, cw, ch/2)
	case '▄':
		return rect(0, ch/2, cw, ch/2)
	case '▏':
		return rect(0, 0, e, ch)
	case '▕':
		return rect(cw-e, 0, e, ch)
	case '▔':
		return rect(0, 0, cw, v)
	case '▁':
		return rect(0, ch-v, cw, v)
	case 0x1FB7C: // left and lower one eighth
		return rect(0, 0, e, ch) + rect(0, ch-v, cw, v)
	case 0x1FB7D: // left and upper one eighth
		return rect(0, 0, e, ch) + rect(0, 0, cw, v)
	case 0x1FB7E: // right and upper one eighth
		return rect(cw-e, 0, e, ch) + rect(0, 0, cw, v)
	case 0x1FB7F: // right and lower one eighth
		return rect(cw-e, 0, e, ch) + rect(0, ch-v, cw, v)
	}
	if r[0] >= 0x1FB70 && r[0] <= 0x1FB75 { // vertical one eighth, columns 2 to 7
		return rect(float64(r[0]-0x1FB70+1)*e, 0, e, ch)
	}
	if r[0] >= 0x1FB76 && r[0] <= 0x1FB7B { // horizontal one eighth, rows 2 to 7
		return rect(0, float64(r[0]-0x1FB76+1)*v, cw, v)
	}
	// Light box drawing: which of the four arms the glyph has.
	arms, ok := map[rune]string{
		'─': "lr", '│': "ud", '┌': "rd", '┐': "ld", '└': "ru", '┘': "lu",
		'├': "udr", '┤': "udl", '┬': "lrd", '┴': "lru", '┼': "udlr",
		'╭': "rd", '╮': "ld", '╰': "ru", '╯': "lu",
	}[r[0]]
	if !ok {
		return ""
	}
	cx, cy, t := x+cw/2, y+ch/2, 1.2
	var b strings.Builder
	for _, a := range arms {
		switch a {
		case 'l':
			fmt.Fprintf(&b, `<rect x="%g" y="%g" width="%g" height="%g" fill="%s"/>`, x, cy-t/2, cw/2+t/2, t, fill)
		case 'r':
			fmt.Fprintf(&b, `<rect x="%g" y="%g" width="%g" height="%g" fill="%s"/>`, cx-t/2, cy-t/2, cw/2+t/2, t, fill)
		case 'u':
			fmt.Fprintf(&b, `<rect x="%g" y="%g" width="%g" height="%g" fill="%s"/>`, cx-t/2, y, t, ch/2+t/2, fill)
		case 'd':
			fmt.Fprintf(&b, `<rect x="%g" y="%g" width="%g" height="%g" fill="%s"/>`, cx-t/2, cy-t/2, t, ch/2+t/2, fill)
		}
	}
	return b.String()
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// screenGlyphs lists the screen's non-ASCII glyphs, for checking which the
// SVG draws as shapes.
func screenGlyphs(s *screen) []string {
	seen := map[string]bool{}
	for y := 0; y < s.height; y++ {
		for x := 0; x < s.width; x++ {
			if c := s.buf.CellAt(x, y); c != nil && c.Content != "" && c.Content[0] >= 0x80 {
				seen[c.Content] = true
			}
		}
	}
	var out []string
	for g := range seen {
		out = append(out, fmt.Sprintf("%s U+%04X", g, []rune(g)[0]))
	}
	sort.Strings(out)
	return out
}
