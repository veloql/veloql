package schema

import (
	"encoding/json"
	"fmt"
	"strings"
)

// SDL renders the introspected type system for schema-aware editor services.
func (s *Schema) SDL() string { return s.sdl(nil) }

// TypeSDL renders one named type as SDL, with its descriptions, for readers
// that need a type rather than the whole schema. ok is false when the schema
// has no such type.
func (s *Schema) TypeSDL(name string) (sdl string, ok bool) {
	t := s.Type(name)
	if t == nil {
		return "", false
	}
	return s.sdl(t), true
}

// builtinType reports the types SDL leaves out: introspection types and the
// specified scalars.
func builtinType(t *Type) bool {
	return strings.HasPrefix(t.Name, "__") || t.Kind == "SCALAR" && (t.Name == "String" || t.Name == "Int" || t.Name == "Float" || t.Name == "Boolean" || t.Name == "ID")
}

// sdl renders the whole schema, or only the type only when it is not nil.
func (s *Schema) sdl(only *Type) string {
	var out strings.Builder
	quote := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	description := func(s string) {
		if s != "" {
			fmt.Fprintln(&out, quote(s))
		}
	}
	deprecated := func(yes bool, reason string) string {
		if !yes {
			return ""
		}
		return " @deprecated(reason: " + quote(reason) + ")"
	}
	input := func(v InputValue) string {
		text := v.Name + ": " + v.Type.String()
		if v.DefaultValue != nil {
			text += " = " + *v.DefaultValue
		}
		return text + deprecated(v.IsDeprecated, v.DeprecationReason)
	}
	args := func(values []InputValue) string {
		if len(values) == 0 {
			return ""
		}
		parts := make([]string, len(values))
		for i, v := range values {
			parts[i] = input(v)
			if v.Description != "" {
				parts[i] = quote(v.Description) + " " + parts[i]
			}
		}
		return "(" + strings.Join(parts, ", ") + ")"
	}
	writeType := func(t *Type) {
		description(t.Description)
		switch t.Kind {
		case "SCALAR":
			fmt.Fprintf(&out, "scalar %s", t.Name)
			if t.SpecifiedByURL != "" {
				fmt.Fprintf(&out, " @specifiedBy(url: %s)", quote(t.SpecifiedByURL))
			}
			fmt.Fprintln(&out)
		case "UNION":
			members := make([]string, len(t.PossibleTypes))
			for i, r := range t.PossibleTypes {
				members[i] = r.Name
			}
			fmt.Fprintf(&out, "union %s = %s\n", t.Name, strings.Join(members, " | "))
		default:
			kind := map[string]string{"OBJECT": "type", "INTERFACE": "interface", "INPUT_OBJECT": "input", "ENUM": "enum"}[t.Kind]
			fmt.Fprintf(&out, "%s %s", kind, t.Name)
			if len(t.Interfaces) > 0 {
				names := make([]string, len(t.Interfaces))
				for i, r := range t.Interfaces {
					names[i] = r.Name
				}
				fmt.Fprintf(&out, " implements %s", strings.Join(names, " & "))
			}
			if t.IsOneOf != nil && *t.IsOneOf {
				fmt.Fprint(&out, " @oneOf")
			}
			fmt.Fprintln(&out, " {")
			for _, f := range t.Fields {
				description(f.Description)
				fmt.Fprintf(&out, "  %s%s: %s%s\n", f.Name, args(f.Args), f.Type.String(), deprecated(f.IsDeprecated, f.DeprecationReason))
			}
			for _, v := range t.InputFields {
				description(v.Description)
				fmt.Fprintf(&out, "  %s\n", input(v))
			}
			for _, v := range t.EnumValues {
				description(v.Description)
				fmt.Fprintf(&out, "  %s%s\n", v.Name, deprecated(v.IsDeprecated, v.DeprecationReason))
			}
			fmt.Fprintln(&out, "}")
		}
	}
	if only != nil {
		writeType(only)
		return out.String()
	}
	description(s.Description)
	fmt.Fprintln(&out, "schema {")
	for _, r := range []struct {
		kind string
		ref  *TypeRef
	}{{"query", s.QueryType}, {"mutation", s.MutationType}, {"subscription", s.SubscriptionType}} {
		if r.ref != nil {
			fmt.Fprintf(&out, "  %s: %s\n", r.kind, r.ref.Name)
		}
	}
	fmt.Fprintln(&out, "}")
	for i := range s.Types {
		if t := &s.Types[i]; !builtinType(t) {
			writeType(t)
		}
	}
	for _, d := range s.Directives {
		if d.Name == "skip" || d.Name == "include" || d.Name == "deprecated" || d.Name == "specifiedBy" || d.Name == "oneOf" {
			continue
		}
		description(d.Description)
		fmt.Fprintf(&out, "directive @%s%s", d.Name, args(d.Args))
		if d.IsRepeatable {
			fmt.Fprint(&out, " repeatable")
		}
		fmt.Fprintf(&out, " on %s\n", strings.Join(d.Locations, " | "))
	}
	return out.String()
}
