// Package schema adapts GraphQL introspection JSON and HTTP endpoints into a
// validated, standalone schema model. It uses only the Go standard library.
package schema

import (
	"encoding/json"
	"errors"
	"fmt"
)

var errIncompleteRef = errors.New("incomplete type reference")

// TypeRef represents a named type or a LIST/NON_NULL wrapper.
type TypeRef struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	OfType *TypeRef `json:"ofType"`
}

// String returns the GraphQL type notation, for example [User!]!.
func (r TypeRef) String() string {
	if r.OfType != nil {
		if r.Kind == "NON_NULL" {
			return r.OfType.String() + "!"
		}
		if r.Kind == "LIST" {
			return "[" + r.OfType.String() + "]"
		}
	}
	return r.Name
}

// Named returns the name beneath any LIST/NON_NULL wrappers.
func (r TypeRef) Named() string {
	for r.OfType != nil {
		r = *r.OfType
	}
	return r.Name
}

// InputValue models a field argument, directive argument, or input object field.
// DefaultValue contains GraphQL source text; nil means no default was supplied.
type InputValue struct {
	Name              string  `json:"name"`
	Description       string  `json:"description"`
	Type              TypeRef `json:"type"`
	DefaultValue      *string `json:"defaultValue"`
	IsDeprecated      bool    `json:"isDeprecated"`
	DeprecationReason string  `json:"deprecationReason"`
}

// Field models an object or interface field.
type Field struct {
	Name              string       `json:"name"`
	Description       string       `json:"description"`
	Args              []InputValue `json:"args"`
	Type              TypeRef      `json:"type"`
	IsDeprecated      bool         `json:"isDeprecated"`
	DeprecationReason string       `json:"deprecationReason"`
}

// EnumValue models an enum member.
type EnumValue struct {
	Name              string `json:"name"`
	Description       string `json:"description"`
	IsDeprecated      bool   `json:"isDeprecated"`
	DeprecationReason string `json:"deprecationReason"`
}

// Type models a named GraphQL type and its introspection metadata.
// A nil IsOneOf means the server did not supply that optional metadata.
type Type struct {
	Kind           string       `json:"kind"`
	Name           string       `json:"name"`
	Description    string       `json:"description"`
	Fields         []Field      `json:"fields"`
	InputFields    []InputValue `json:"inputFields"`
	Interfaces     []TypeRef    `json:"interfaces"`
	PossibleTypes  []TypeRef    `json:"possibleTypes"`
	EnumValues     []EnumValue  `json:"enumValues"`
	SpecifiedByURL string       `json:"specifiedByURL"`
	IsOneOf        *bool        `json:"isOneOf"`
}

// Directive models a directive definition, including its supported locations.
type Directive struct {
	Name              string       `json:"name"`
	Description       string       `json:"description"`
	IsRepeatable      bool         `json:"isRepeatable"`
	IsDeprecated      bool         `json:"isDeprecated"`
	DeprecationReason string       `json:"deprecationReason"`
	Locations         []string     `json:"locations"`
	Args              []InputValue `json:"args"`
}

// Schema is a validated introspection snapshot. Treat snapshots as read-only;
// changing Types or type names would invalidate the lookup index.
type Schema struct {
	Description      string      `json:"description"`
	QueryType        *TypeRef    `json:"queryType"`
	MutationType     *TypeRef    `json:"mutationType"`
	SubscriptionType *TypeRef    `json:"subscriptionType"`
	Types            []Type      `json:"types"`
	Directives       []Directive `json:"directives"`
	// Raw is an owned copy of the original input, excluded from JSON encoding.
	Raw    json.RawMessage `json:"-"`
	byName map[string]*Type
}

// Type returns the named type, or nil if it does not exist.
func (s *Schema) Type(name string) *Type { return s.byName[name] }

// Parse accepts a GraphQL response (data.__schema), an __schema envelope,
// or a bare schema object. GraphQL errors and incomplete references are rejected.
// It validates structural references, not every GraphQL schema validity rule.
func Parse(data []byte) (*Schema, error) {
	var envelope struct {
		Data   json.RawMessage
		Schema json.RawMessage `json:"__schema"`
		Errors []struct{ Message string }
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("introspection JSON: %w", err)
	}
	if len(envelope.Errors) > 0 {
		return nil, fmt.Errorf("introspection: %s", envelope.Errors[0].Message)
	}
	raw := data
	if envelope.Data != nil {
		raw = envelope.Data
		envelope.Schema = nil
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return nil, fmt.Errorf("introspection data: %w", err)
		}
	}
	if envelope.Schema != nil {
		raw = envelope.Schema
	}
	var s Schema
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("introspection schema: %w", err)
	}
	if s.QueryType == nil || s.QueryType.Name == "" || len(s.Types) == 0 {
		return nil, fmt.Errorf("introspection has no query root or types")
	}
	s.Raw = append([]byte(nil), data...)
	s.byName = make(map[string]*Type, len(s.Types))
	for i := range s.Types {
		t := &s.Types[i]
		if t.Name == "" || s.byName[t.Name] != nil {
			return nil, fmt.Errorf("empty or duplicate type %q", t.Name)
		}
		if !namedKind(t.Kind) {
			return nil, fmt.Errorf("%s: invalid named type kind %q", t.Name, t.Kind)
		}
		s.byName[t.Name] = t
	}
	if err := s.validateReferences(); err != nil {
		return nil, err
	}
	return &s, nil
}

func (s *Schema) validateReferences() error {
	check := func(r TypeRef) error {
		for depth := 0; r.Kind == "LIST" || r.Kind == "NON_NULL"; depth++ {
			if r.OfType == nil {
				return errIncompleteRef
			}
			if depth >= 64 {
				return fmt.Errorf("type reference exceeds 64 wrappers")
			}
			if r.Name != "" || (r.Kind == "NON_NULL" && r.OfType.Kind == "NON_NULL") {
				return fmt.Errorf("invalid %s wrapper", r.Kind)
			}
			r = *r.OfType
		}
		if r.Name == "" || s.Type(r.Name) == nil {
			return fmt.Errorf("unknown referenced type %q", r.Name)
		}
		if r.OfType != nil || (r.Kind != "" && r.Kind != s.Type(r.Name).Kind) {
			return fmt.Errorf("invalid reference to %q", r.Name)
		}
		return nil
	}
	for _, root := range []*TypeRef{s.QueryType, s.MutationType, s.SubscriptionType} {
		if root != nil {
			if err := check(*root); err != nil {
				return err
			}
			if root.OfType != nil || s.Type(root.Name) == nil || s.Type(root.Name).Kind != "OBJECT" {
				return fmt.Errorf("operation root must be an object")
			}
		}
	}
	for _, t := range s.Types {
		var refs []TypeRef
		for _, f := range t.Fields {
			refs = append(refs, f.Type)
			for _, a := range f.Args {
				refs = append(refs, a.Type)
			}
		}
		for _, f := range t.InputFields {
			refs = append(refs, f.Type)
		}
		refs = append(refs, t.Interfaces...)
		refs = append(refs, t.PossibleTypes...)
		for _, r := range refs {
			if err := check(r); err != nil {
				return fmt.Errorf("%s: %w", t.Name, err)
			}
		}
	}
	for _, d := range s.Directives {
		for _, a := range d.Args {
			if err := check(a.Type); err != nil {
				return err
			}
		}
	}
	return nil
}

func namedKind(kind string) bool {
	switch kind {
	case "SCALAR", "OBJECT", "INTERFACE", "UNION", "ENUM", "INPUT_OBJECT":
		return true
	default:
		return false
	}
}
