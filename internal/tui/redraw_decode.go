package tui

import (
	"fmt"
	"image/color"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/neovim/go-client/msgpack"
	nvim "github.com/neovim/go-client/nvim"
)

// The redraw notification decoded straight from the RPC stream into typed
// events. VeloQL pins one Neovim, so the events it draws
// have one schema: redrawSchema, which TestRedrawSchemaMatchesThisNeovim
// checks against that Neovim's api_info(). An event that does not match it is
// reported (redrawEvent.err), never guessed at. Events VeloQL does not draw
// are skipped, as the UI protocol asks of every client.

type redrawKind uint8

const (
	redrawIgnored redrawKind = iota
	redrawFlush
	redrawDefaultColors
	redrawHighlight
	redrawGridResize
	redrawGridClear
	redrawCursorGoto
	redrawGridLine
	redrawGridScroll
	redrawGridDestroy
	redrawWinPos
	redrawWinFloatPos
	redrawWinExternalPos
	redrawWinHide
	redrawWinClose
	redrawMsgSetPos
)

// A parameter's type, as api_info() names it.
type redrawParam uint8

const (
	paramInteger redrawParam = iota
	paramFloat
	paramBoolean
	paramString
	paramWindow
	paramDictionary
	paramArray
)

var redrawParamNames = [...]string{"Integer", "Float", "Boolean", "String", "Window", "Dictionary", "Array"}

type redrawEventSchema struct {
	kind   redrawKind
	params []redrawParam
	name   string
}

const (
	pI, pF, pB, pS, pW, pD, pA = paramInteger, paramFloat, paramBoolean, paramString, paramWindow, paramDictionary, paramArray
)

// redrawSchema is Neovim v0.12.6's parameters for each event VeloQL draws.
var redrawSchema = map[string]redrawEventSchema{
	"flush":              {kind: redrawFlush, params: nil},
	"default_colors_set": {kind: redrawDefaultColors, params: []redrawParam{pI, pI, pI, pI, pI}},
	"hl_attr_define":     {kind: redrawHighlight, params: []redrawParam{pI, pD, pD, pA}},
	"grid_resize":        {kind: redrawGridResize, params: []redrawParam{pI, pI, pI}},
	"grid_clear":         {kind: redrawGridClear, params: []redrawParam{pI}},
	"grid_cursor_goto":   {kind: redrawCursorGoto, params: []redrawParam{pI, pI, pI}},
	"grid_line":          {kind: redrawGridLine, params: []redrawParam{pI, pI, pI, pA, pB}},
	"grid_scroll":        {kind: redrawGridScroll, params: []redrawParam{pI, pI, pI, pI, pI, pI, pI}},
	"grid_destroy":       {kind: redrawGridDestroy, params: []redrawParam{pI}},
	"win_pos":            {kind: redrawWinPos, params: []redrawParam{pI, pW, pI, pI, pI, pI}},
	"win_float_pos":      {kind: redrawWinFloatPos, params: []redrawParam{pI, pW, pS, pI, pF, pF, pB, pI, pI, pI, pI}},
	"win_external_pos":   {kind: redrawWinExternalPos, params: []redrawParam{pI, pW}},
	"win_hide":           {kind: redrawWinHide, params: []redrawParam{pI}},
	"win_close":          {kind: redrawWinClose, params: []redrawParam{pI}},
	"msg_set_pos":        {kind: redrawMsgSetPos, params: []redrawParam{pI, pI, pB, pS, pI, pI}},
}

func init() {
	for name, s := range redrawSchema {
		s.name = name
		redrawSchema[name] = s
	}
}

// redrawEvent is one event name with each of its calls.
type redrawEvent struct {
	kind  redrawKind
	name  string
	calls []redrawCall
	err   error
}

// redrawCall is one call's parameters by type, each list in schema order:
// ints[0] is always the grid. A Dictionary is decoded only for
// hl_attr_define's rgb_attrs, an Array only for grid_line's cells.
type redrawCall struct {
	ints   [7]int
	floats [2]float64
	text   string // win_float_pos anchor
	win    int
	attrs  redrawAttrs
	cells  []redrawCell
}

// redrawCell is one grid_line cell: hl -1 repeats the previous cell's.
type redrawCell struct {
	text   string
	hl     int
	repeat int
}

// redrawAttrs is the part of an rgb_attrs map VeloQL draws. A color is -1
// when the highlight does not set it.
type redrawAttrs struct {
	fg, bg, sp                           int
	bold, italic, strikethrough, reverse bool
	underline                            uv.Underline
}

// asciiText holds one string per ASCII byte, so a grid_line cell of plain
// text allocates nothing.
var asciiText = func() (t [128]string) {
	for i := range t {
		t[i] = string(rune(i))
	}
	return t
}()

func (e *redrawEvent) fail(format string, args ...interface{}) {
	if e.err == nil {
		e.err = fmt.Errorf("redraw %s: "+format, append([]interface{}{e.name}, args...)...)
	}
}

// UnmarshalMsgPack decodes [name, call...] with each call an array of the
// schema's parameters. It always consumes the whole event, so a mismatch
// leaves the rest of the notification decodable.
func (e *redrawEvent) UnmarshalMsgPack(d *msgpack.Decoder) error {
	*e = redrawEvent{}
	if d.Type() != msgpack.ArrayLen {
		e.fail("is a %s, not an array", d.Type())
		return d.Skip()
	}
	n := d.Len()
	if n == 0 {
		e.fail("has no name")
		return nil
	}
	if err := d.Unpack(); err != nil {
		return err
	}
	var schema redrawEventSchema
	known := false
	if d.Type() != msgpack.String {
		e.fail("name is a %s", d.Type())
		if err := d.Skip(); err != nil {
			return err
		}
	} else if schema, known = redrawSchema[string(d.BytesNoCopy())]; known {
		// The lookup converts without allocating; only an unknown name is copied.
		e.kind, e.name = schema.kind, schema.name
		e.calls = make([]redrawCall, 0, n-1)
	} else {
		e.name = string(d.BytesNoCopy())
	}
	for i := 1; i < n; i++ {
		if err := d.Unpack(); err != nil {
			return err
		}
		if !known {
			if err := d.Skip(); err != nil {
				return err
			}
			continue
		}
		var call redrawCall
		if err := e.decodeCall(d, schema.params, &call); err != nil {
			return err
		}
		e.calls = append(e.calls, call)
	}
	return nil
}

func (e *redrawEvent) decodeCall(d *msgpack.Decoder, params []redrawParam, call *redrawCall) error {
	if d.Type() != msgpack.ArrayLen {
		e.fail("call is a %s, not an array", d.Type())
		return d.Skip()
	}
	n := d.Len()
	if n != len(params) {
		e.fail("has %d parameters, this Neovim sends %d", n, len(params))
	}
	ints, floats, dicts, arrays := 0, 0, 0, 0
	for i := 0; i < n; i++ {
		if err := d.Unpack(); err != nil {
			return err
		}
		if i >= len(params) {
			if err := d.Skip(); err != nil {
				return err
			}
			continue
		}
		var err error
		switch params[i] {
		case paramInteger:
			if v, ok := e.integer(d, i); ok && ints < len(call.ints) {
				call.ints[ints] = v
			}
			ints++
		case paramFloat:
			if d.Type() == msgpack.Float && floats < len(call.floats) {
				call.floats[floats] = d.Float()
			} else if d.Type() != msgpack.Float {
				e.fail("parameter %d is a %s, not a Float", i, d.Type())
				err = d.Skip()
			}
			floats++
		case paramBoolean:
			if d.Type() != msgpack.Bool {
				e.fail("parameter %d is a %s, not a Boolean", i, d.Type())
				err = d.Skip()
			}
		case paramString:
			if d.Type() == msgpack.String {
				call.text = string(d.BytesNoCopy())
			} else {
				e.fail("parameter %d is a %s, not a String", i, d.Type())
				err = d.Skip()
			}
		case paramWindow:
			var w nvim.Window
			if werr := w.UnmarshalMsgPack(d); werr != nil {
				e.fail("parameter %d: %v", i, werr)
			}
			call.win = int(w)
		case paramDictionary:
			if d.Type() != msgpack.MapLen {
				e.fail("parameter %d is a %s, not a Dictionary", i, d.Type())
				err = d.Skip()
			} else if e.kind == redrawHighlight && dicts == 0 {
				err = e.decodeAttrs(d, &call.attrs)
			} else {
				err = d.Skip()
			}
			dicts++
		case paramArray:
			if d.Type() != msgpack.ArrayLen {
				e.fail("parameter %d is a %s, not an Array", i, d.Type())
				err = d.Skip()
			} else if e.kind == redrawGridLine && arrays == 0 {
				call.cells, err = e.decodeCells(d)
			} else {
				err = d.Skip()
			}
			arrays++
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// integer reads the current value as an Integer, skipping anything else.
func (e *redrawEvent) integer(d *msgpack.Decoder, i int) (int, bool) {
	switch d.Type() {
	case msgpack.Int:
		return int(d.Int()), true
	case msgpack.Uint:
		return int(d.Uint()), true
	}
	e.fail("parameter %d is a %s, not an Integer", i, d.Type())
	d.Skip()
	return 0, false
}

func (e *redrawEvent) decodeCells(d *msgpack.Decoder) ([]redrawCell, error) {
	n := d.Len()
	cells := make([]redrawCell, 0, n)
	for i := 0; i < n; i++ {
		if err := d.Unpack(); err != nil {
			return cells, err
		}
		if d.Type() != msgpack.ArrayLen || d.Len() < 1 || d.Len() > 3 {
			e.fail("cell %d is a %s of %d", i, d.Type(), d.Len())
			if err := d.Skip(); err != nil {
				return cells, err
			}
			continue
		}
		parts := d.Len()
		cell := redrawCell{hl: -1, repeat: 1}
		for k := 0; k < parts; k++ {
			if err := d.Unpack(); err != nil {
				return cells, err
			}
			if k == 0 {
				if d.Type() != msgpack.String {
					e.fail("cell %d text is a %s", i, d.Type())
					if err := d.Skip(); err != nil {
						return cells, err
					}
					continue
				}
				if b := d.BytesNoCopy(); len(b) == 1 && b[0] < 128 {
					cell.text = asciiText[b[0]]
				} else {
					cell.text = string(b)
				}
				continue
			}
			v, _ := e.integer(d, k)
			if k == 1 {
				cell.hl = v
			} else {
				cell.repeat = v
			}
		}
		cells = append(cells, cell)
	}
	return cells, nil
}

func (e *redrawEvent) decodeAttrs(d *msgpack.Decoder, a *redrawAttrs) error {
	*a = redrawAttrs{fg: -1, bg: -1, sp: -1}
	var curl, double, dotted, dashed, single bool
	n := d.Len()
	for i := 0; i < n; i++ {
		if err := d.Unpack(); err != nil {
			return err
		}
		if d.Type() != msgpack.String {
			e.fail("attribute key is a %s", d.Type())
			if err := d.Skip(); err != nil {
				return err
			}
			if err := d.Unpack(); err != nil {
				return err
			}
			if err := d.Skip(); err != nil {
				return err
			}
			continue
		}
		key := string(d.BytesNoCopy())
		if err := d.Unpack(); err != nil {
			return err
		}
		var color *int
		var flag *bool
		switch key {
		case "foreground":
			color = &a.fg
		case "background":
			color = &a.bg
		case "special":
			color = &a.sp
		case "bold":
			flag = &a.bold
		case "italic":
			flag = &a.italic
		case "strikethrough":
			flag = &a.strikethrough
		case "reverse":
			flag = &a.reverse
		case "undercurl":
			flag = &curl
		case "underdouble":
			flag = &double
		case "underdotted":
			flag = &dotted
		case "underdashed":
			flag = &dashed
		case "underline":
			flag = &single
		default:
			if err := d.Skip(); err != nil {
				return err
			}
			continue
		}
		switch {
		case color != nil:
			if v, ok := e.integer(d, i); ok {
				*color = v
			}
		case d.Type() == msgpack.Bool:
			*flag = d.Bool()
		default:
			e.fail("attribute %s is a %s, not a Boolean", key, d.Type())
			if err := d.Skip(); err != nil {
				return err
			}
		}
	}
	// Neovim sends at most one underline flavor; a fixed order decides if not.
	switch {
	case curl:
		a.underline = uv.UnderlineCurly
	case double:
		a.underline = uv.UnderlineDouble
	case dotted:
		a.underline = uv.UnderlineDotted
	case dashed:
		a.underline = uv.UnderlineDashed
	case single:
		a.underline = uv.UnderlineSingle
	}
	return nil
}

// rgbColor is a 24-bit color, or nil for -1 (not set).
func rgbColor(n int) color.Color {
	if n < 0 {
		return nil
	}
	return color.RGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 255}
}

// highlightStyle is the style of one hl_attr_define: the default colors,
// overridden by what the highlight sets.
func highlightStyle(base uv.Style, a redrawAttrs) uv.Style {
	style := base
	if a.fg >= 0 {
		style.Fg = rgbColor(a.fg)
	}
	if a.bg >= 0 {
		style.Bg = rgbColor(a.bg)
	}
	if a.sp >= 0 {
		style.UnderlineColor = rgbColor(a.sp)
	}
	if a.bold {
		style.Attrs |= uv.AttrBold
	}
	if a.italic {
		style.Attrs |= uv.AttrItalic
	}
	if a.strikethrough {
		style.Attrs |= uv.AttrStrikethrough
	}
	if a.underline != uv.UnderlineNone {
		style.Underline = a.underline
	}
	if a.reverse {
		style.Fg, style.Bg = style.Bg, style.Fg
	}
	return style
}
