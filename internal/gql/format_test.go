package gql

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/formatter"
	"github.com/vektah/gqlparser/v2/lexer"
	"github.com/vektah/gqlparser/v2/parser"
)

// The corpus in testdata/format holds every document kind the editor formats
// (query.graphql, variables.json, headers.json, environments.jsonc). Biome
// 2.5.15's output for each, recorded before it was replaced, is in
// testdata/format/biome, with its exit codes in biome/STATUS. Go's output is
// in testdata/format/go (VELOQL_UPDATE_FORMAT=1 rewrites it).
//
// Byte-identical output to Biome is not the goal (execution contract, P6).
// Formatting passes when it is idempotent, every comment survives in order,
// the document's AST is unchanged, and text that does not parse is returned
// byte-identical.
func TestFormatCorpus(t *testing.T) {
	status := biomeStatus(t)
	inputs, err := filepath.Glob("testdata/format/*.*")
	if err != nil || len(inputs) < 20 {
		t.Fatalf("corpus missing: %d files, %v", len(inputs), err)
	}
	for _, path := range inputs {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			input := readFile(t, path)
			out, err := Format(name, input)
			parses := documentParses(name, input)
			if !parses {
				if !errors.Is(err, ErrUnchanged) || out != input {
					t.Fatalf("unparseable text changed or no error: err=%v\n%s", err, out)
				}
			} else {
				if err != nil {
					t.Fatalf("valid document not formatted: %v", err)
				}
				again, err := Format(name, out)
				if err != nil || again != out {
					t.Fatalf("not idempotent (%v):\nfirst:\n%s\nsecond:\n%s", err, out, again)
				}
				if a, b := comments(t, name, input), comments(t, name, out); !reflect.DeepEqual(a, b) {
					t.Fatalf("comments changed:\nbefore %q\nafter  %q", a, b)
				}
				if a, b := canonical(t, name, input), canonical(t, name, out); !reflect.DeepEqual(a, b) {
					t.Fatalf("AST changed:\nbefore %#v\nafter  %#v", a, b)
				}
			}
			// Go is not more permissive than Biome: what Biome rejected, Go
			// leaves byte-identical too.
			if status[name] != 0 && (err == nil || out != input) {
				t.Fatalf("Biome rejected this document but Go formatted it:\n%s", out)
			}
			golden := filepath.Join("testdata/format/go", name)
			if os.Getenv("VELOQL_UPDATE_FORMAT") == "1" {
				if err := os.WriteFile(golden, []byte(out), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if want := readFile(t, golden); out != want {
				t.Fatalf("output differs from %s:\n%s", golden, out)
			}
		})
	}
}

// Every corpus document Biome formatted, Go formats too, except a schema
// (SDL) document: the query editor formats executable documents only.
func TestFormatCorpusCoversWhatBiomeFormatted(t *testing.T) {
	for name, code := range biomeStatus(t) {
		if code != 0 || name == "schema_sdl.graphql" {
			continue
		}
		if _, err := Format(name, readFile(t, filepath.Join("testdata/format", name))); err != nil {
			t.Errorf("%s: Biome formatted it, Go did not: %v", name, err)
		}
	}
}

// The specific placements the corpus relies on, asserted line by line.
func TestFormatGraphQLKeepsCommentPlacement(t *testing.T) {
	out, err := FormatGraphQL("query Q($a: ID! # on a\n) {\n  # own line\n  f(a:$a){ x # after x\n y }\n  # before close\n}\n# end")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"query Q(",
		"  $a: ID! # on a",
		") {",
		"  # own line",
		"  f(a: $a) {",
		"    x # after x",
		"    y",
		"  }",
		"  # before close",
		"}",
		"# end",
	}
	if got := strings.Split(out, "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("lines:\n%q\nwant\n%q", got, want)
	}
}

func TestFormatGraphQLKeepsDefinitionOrderAndSpelling(t *testing.T) {
	in := "fragment F on T { a }\nquery { ...F s(t: \"\"\"\n  x\n\"\"\", u: \"\\u00e9\", n: 1.50E3) }"
	out, err := FormatGraphQL(in)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"fragment F on T {",
		"  a",
		"}",
		"query {",
		"  ...F",
		"  s(t: \"\"\"",
		"  x",
		"\"\"\", u: \"\\u00e9\", n: 1.50E3)",
		"}",
	}
	if got := strings.Split(out, "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("lines:\n%q\nwant\n%q", got, want)
	}
}

func TestFormatJSONCKeepsComments(t *testing.T) {
	out, err := FormatJSONC("{ // first\n\"a\": {\"b\": 1,}, /* x */\n\n\"c\": [] }")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"{ // first",
		"  \"a\": {",
		"    \"b\": 1",
		"  }, /* x */",
		"",
		"  \"c\": []",
		"}",
	}
	if got := strings.Split(out, "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("lines:\n%q\nwant\n%q", got, want)
	}
}

func biomeStatus(t *testing.T) map[string]int {
	t.Helper()
	status := map[string]int{}
	for _, line := range strings.Split(strings.TrimSpace(readFile(t, "testdata/format/biome/STATUS")), "\n") {
		var name string
		var code int
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Fatalf("bad STATUS line %q", line)
		}
		name = fields[0]
		if fields[1] != "0" {
			code = 1
		}
		status[name] = code
	}
	return status
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func documentParses(name, text string) bool {
	switch filepath.Ext(name) {
	case ".graphql":
		_, err := parser.ParseQuery(&ast.Source{Input: text})
		return err == nil
	case ".json":
		return json.Valid([]byte(text))
	case ".jsonc":
		toks, ok := lexJSONC([]rune(text))
		if !ok {
			return false
		}
		_, ok = strictJSON(toks)
		return ok
	}
	return false
}

func comments(t *testing.T, name, text string) []string {
	t.Helper()
	var out []string
	if filepath.Ext(name) == ".graphql" {
		toks, ok := lexGraphQL(text, []rune(text))
		if !ok {
			t.Fatal("does not lex")
		}
		for _, tok := range toks {
			if tok.kind == lexer.Comment {
				out = append(out, tok.raw)
			}
		}
		return out
	}
	toks, ok := lexJSONC([]rune(text))
	if !ok {
		t.Fatal("does not lex")
	}
	for _, tok := range toks {
		if tok.kind == jsonComment {
			out = append(out, tok.raw)
		}
	}
	return out
}

// canonical is the document's AST without positions or comments: for
// GraphQL, gqlparser's own printing of each definition in order; for JSON,
// the decoded value with numbers kept as written.
func canonical(t *testing.T, name, text string) interface{} {
	t.Helper()
	if filepath.Ext(name) == ".graphql" {
		doc, err := parser.ParseQuery(&ast.Source{Input: text})
		if err != nil {
			t.Fatal(err)
		}
		var defs []string
		for _, op := range doc.Operations {
			var b bytes.Buffer
			formatter.NewFormatter(&b).FormatQueryDocument(&ast.QueryDocument{Operations: ast.OperationList{op}})
			defs = append(defs, "op:"+b.String())
		}
		for _, f := range doc.Fragments {
			var b bytes.Buffer
			formatter.NewFormatter(&b).FormatQueryDocument(&ast.QueryDocument{Fragments: ast.FragmentDefinitionList{f}})
			defs = append(defs, "fragment:"+b.String())
		}
		// Block strings and escapes are compared as written, not decoded.
		var raw []string
		toks, _ := lexGraphQL(text, []rune(text))
		for _, tok := range toks {
			if tok.kind != lexer.Comment {
				raw = append(raw, tok.raw)
			}
		}
		return []interface{}{defs, raw}
	}
	strict := text
	if filepath.Ext(name) == ".jsonc" {
		toks, _ := lexJSONC([]rune(text))
		strict, _ = strictJSON(toks)
	}
	dec := json.NewDecoder(strings.NewReader(strict))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// Commas are insignificant in GraphQL, so the token check cannot see one put
// inside a list type; assert the spelling of types and values instead.
func TestFormatGraphQLListTypesAndValues(t *testing.T) {
	out, err := FormatGraphQL("query($a:[[ID!]!]=[[1,2],[3]], $b: [String]) { f(x: [$a, {k: [1]}]) }")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"query ($a: [[ID!]!] = [[1, 2], [3]], $b: [String]) {",
		"  f(x: [$a, { k: [1] }])",
		"}",
	}
	if got := strings.Split(out, "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("lines:\n%q\nwant\n%q", got, want)
	}
}

// An anonymous operation keeps a space before its variables, as Biome and
// Prettier print it (Composer writes these); a named one does not.
func TestFormatGraphQLAnonymousOperationVariables(t *testing.T) {
	for in, want := range map[string]string{
		"query($user_id: ID!) { user(id: $user_id) { __typename } }": "query ($user_id: ID!) {\n  user(id: $user_id) {\n    __typename\n  }\n}",
		"mutation ($a: ID) { a }":                                    "mutation ($a: ID) {\n  a\n}",
		"subscription($a: ID) { a }":                                 "subscription ($a: ID) {\n  a\n}",
		"query Q ($a: ID) { a }":                                     "query Q($a: ID) {\n  a\n}",
	} {
		got, err := FormatGraphQL(in)
		if err != nil || got != want {
			t.Errorf("FormatGraphQL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}
