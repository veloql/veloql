package tui

import (
	"bytes"
	"fmt"

	"github.com/neovim/go-client/msgpack"
	nvim "github.com/neovim/go-client/nvim"
)

// decodeRedraw sends hand-written or recorded events through the production
// decoder: it encodes them as Neovim would and decodes the bytes. JSON has no
// Float or Window type, so it gives each parameter its schema type, and a
// hand-written call shorter than the schema gets zero values for the rest. An
// event that still does not decode panics: the fixture is wrong.
func decodeRedraw(events [][]interface{}) []redrawEvent {
	var buf bytes.Buffer
	enc := msgpack.NewEncoder(&buf)
	for _, event := range events {
		out := append([]interface{}(nil), event...)
		if schema, ok := redrawSchema[fmt.Sprint(event[0])]; ok {
			for i := 1; i < len(out); i++ {
				call, _ := out[i].([]interface{})
				typed := make([]interface{}, max(len(call), len(schema.params)))
				for k := range typed {
					var v interface{}
					if k < len(call) {
						v = call[k]
					}
					if k < len(schema.params) {
						v = redrawFixtureValue(schema.params[k], v)
					}
					typed[k] = v
				}
				out[i] = typed
			}
		}
		if err := enc.Encode(out); err != nil {
			panic(err)
		}
	}
	dec := msgpack.NewDecoder(&buf)
	decoded := make([]redrawEvent, len(events))
	for i := range decoded {
		if err := dec.Decode(&decoded[i]); err != nil {
			panic(err)
		}
		if decoded[i].err != nil {
			panic(decoded[i].err)
		}
	}
	return decoded
}

func redrawFixtureValue(param redrawParam, v interface{}) interface{} {
	number := func() (float64, bool) {
		switch n := v.(type) {
		case int:
			return float64(n), true
		case int64:
			return float64(n), true
		case uint64:
			return float64(n), true
		case float64:
			return n, true
		case nvim.Window:
			return float64(n), true
		}
		return 0, false
	}
	switch param {
	case paramFloat:
		if n, ok := number(); ok || v == nil {
			return n
		}
	case paramWindow:
		if n, ok := number(); ok || v == nil {
			return nvim.Window(int(n))
		}
	case paramInteger:
		if v == nil {
			return 0
		}
	case paramBoolean:
		if v == nil {
			return false
		}
	case paramString:
		if v == nil {
			return ""
		}
	case paramDictionary:
		if m, ok := v.(map[string]interface{}); v == nil || ok && m == nil {
			return map[string]interface{}{}
		}
	case paramArray:
		if a, ok := v.([]interface{}); v == nil || ok && a == nil {
			return []interface{}{}
		}
	}
	return v
}

// redrawGeneric applies hand-written or recorded events as Neovim's would be.
func (p *neovimEditor) redrawGeneric(events [][]interface{}) { p.redraw(decodeRedraw(events)) }
