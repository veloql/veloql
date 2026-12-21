package viewer

import (
	"bytes"
	"testing"
)

func TestPrettyIndentsJSONAndKeepsOtherBodies(t *testing.T) {
	for _, c := range []struct {
		body, want string
		json       bool
	}{
		{`{"b":1.50,"a":[true,null]}`, "{\n  \"b\": 1.50,\n  \"a\": [\n    true,\n    null\n  ]\n}", true},
		{`"text"`, `"text"`, true},
		{`{}`, `{}`, true},
		{"<html>upstream down</html>", "<html>upstream down</html>", false},
		{`{"a":1`, `{"a":1`, false},
		{"", "", false},
	} {
		got, isJSON := Pretty([]byte(c.body))
		if !bytes.Equal(got, []byte(c.want)) || isJSON != c.json {
			t.Errorf("Pretty(%q) = %q, %t; want %q, %t", c.body, got, isJSON, c.want, c.json)
		}
	}
}

// No stored line of a pretty-printed body holds more than one value, however
// large the compact body is.
func TestPrettyBreaksACompactBodyIntoShortLines(t *testing.T) {
	var compact bytes.Buffer
	compact.WriteString(`{"items":[`)
	for i := 0; i < 10000; i++ {
		if i > 0 {
			compact.WriteByte(',')
		}
		compact.WriteString(`{"id":1,"name":"x"}`)
	}
	compact.WriteString(`]}`)
	text, _ := Pretty(compact.Bytes())
	for _, line := range bytes.Split(text, []byte("\n")) {
		if len(line) > 32 {
			t.Fatalf("line of %d bytes: %q", len(line), line)
		}
	}
}
