package viewer

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

// streamCases are bodies whose streamed result must equal json.Valid and
// json.Indent's: valid and invalid JSON, empty containers, every escape,
// numbers at the end of input, and whitespace around and after the value.
var streamCases = []string{
	`{"b":1.50,"a":[true,null]}`, ` { "a" : [ 1 , {} , [ ] ] } ` + "\n", "1 ", `"x"` + "\n\n", "[]\t", " { } ",
	`0`, `-0`, `-0.5e+10`, `1E-2`, `12345678901234567890`, `[1,2.0,-3e3]`, `{"a":{"b":{"c":[[]]}}}`,
	`"é\t\"\\\/\b\f\n\r"`, `{"errors":[{"message":"x"}],"data":null}`, `{"errors":[]}`, `{"data":{"errors":[1]}}`,
	"", " ", `{`, `}`, `[1,]`, `{"a":1,}`, `{"a" 1}`, `{1:2}`, `01`, `1.`, `.5`, `1e`, `-`, `tru`, `nul`, `"abc`, `"\x"`, `"\u12g4"`,
	"\"a\x01\"", `[1 2]`, `{"a":1}{"b":2}`, `1 2`, `<html>`, `{"a":"é ✓ 🍕"}`, `["😀"]`, `{"errors":[1]}`,
}

func TestStreamMatchesEncodingJSON(t *testing.T) {
	random := rand.New(rand.NewSource(7))
	cases := append([]string(nil), streamCases...)
	// Random documents, compact and with random whitespace.
	var gen func(depth int) string
	gen = func(depth int) string {
		switch n := random.Intn(9); {
		case depth > 4 || n < 3:
			return []string{`1`, `-2.5e3`, `"s\"x"`, `true`, `null`, `0.0`, `""`}[random.Intn(7)]
		case n < 6:
			parts := make([]string, random.Intn(4))
			for i := range parts {
				parts[i] = gen(depth + 1)
			}
			return "[" + strings.Join(parts, ",") + "]"
		default:
			parts := make([]string, random.Intn(4))
			for i := range parts {
				parts[i] = `"k` + string(rune('a'+i)) + `":` + gen(depth+1)
			}
			return "{" + strings.Join(parts, ",") + "}"
		}
	}
	for i := 0; i < 500; i++ {
		doc := gen(0)
		cases = append(cases, doc, strings.NewReplacer(",", " ,\n ", ":", " : ", "[", "[ ").Replace(doc))
		// Truncations are invalid documents.
		cases = append(cases, doc[:random.Intn(len(doc)+1)])
	}
	for _, c := range cases {
		facts, err := Scan(strings.NewReader(c))
		if err != nil {
			t.Fatalf("Scan(%q): %v", c, err)
		}
		if facts.JSON != json.Valid([]byte(c)) {
			t.Fatalf("Scan(%q).JSON = %t, json.Valid says %t", c, facts.JSON, !facts.JSON)
		}
		var want bytes.Buffer
		if json.Indent(&want, []byte(c), "", Indent) != nil {
			want.Reset()
			want.WriteString(c)
		}
		var got bytes.Buffer
		if err := Format(&got, strings.NewReader(c), facts.JSON); err != nil {
			t.Fatalf("Format(%q): %v", c, err)
		}
		if got.String() != want.String() {
			t.Fatalf("Format(%q) = %q, json.Indent gives %q", c, got.String(), want.String())
		}
		if pretty, isJSON := Pretty([]byte(c)); isJSON != facts.JSON || string(pretty) != want.String() {
			t.Fatalf("Pretty(%q) disagrees with the stream", c)
		}
	}
}

func TestScanFindsGraphQLErrors(t *testing.T) {
	for body, want := range map[string]bool{
		`{"errors":[{"message":"x"}],"data":null}`: true,
		`{"data":null,"errors":[ {} ]}`:            true,
		`{"errors":[]}`:                            false,
		`{"errors":null}`:                          false,
		`{"data":{"errors":[1]}}`:                  false,
		`[{"errors":[1]}]`:                         false,
		`{"errorsX":[1]}`:                          false,
		`{"errors":[1]`:                            false,
	} {
		facts, err := Scan(strings.NewReader(body))
		if err != nil || facts.GraphQLErrors != want {
			t.Errorf("Scan(%s) errors = %t, %v; want %t", body, facts.GraphQLErrors, err, want)
		}
	}
}

// U8: the header counts GraphQL errors, the entries of the top-level array.
func TestScanCountsGraphQLErrors(t *testing.T) {
	for body, want := range map[string]int{
		`{"errors":[{"message":"x"}],"data":null}`:                     1,
		`{"data":null,"errors":[ {"message":"a"}, {"message":"b"} ]}`:  2,
		`{"errors":[{"path":["a",[1,2]]},{"e":{"errors":[1,2,3]}},3]}`: 3,
		`{"errors":[]}`:           0,
		`{"data":{"errors":[1]}}`: 0,
		`[{"errors":[1]}]`:        0,
		`{"errors":[1]`:           0,
	} {
		facts, err := Scan(strings.NewReader(body))
		if err != nil || facts.ErrorCount != want || facts.GraphQLErrors != (want > 0) {
			t.Errorf("Scan(%s) = %+v, %v; want %d errors", body, facts, err, want)
		}
	}
}
