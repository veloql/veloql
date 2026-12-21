package tui

import (
	"fmt"
	"strings"

	"github.com/veloql/veloql/internal/composer"
	"github.com/veloql/veloql/schema"
)

// Info prioritizes endpoint documentation. Undocumented roots offer browsing
// guidance; built-in scalar descriptions add no endpoint-specific information.
func composerInfo(row *composer.Row, s *schema.Schema) string {
	if row == nil {
		return ""
	}
	root := row.Parent == nil && row.Field == nil && row.Argument == nil && row.Label != ""
	rootSchema := false
	if row.Parent == nil && row.Fragment == "" && row.Type != nil && s != nil {
		for _, ref := range []*schema.TypeRef{s.QueryType, s.MutationType, s.SubscriptionType} {
			if ref != nil && ref.Name == row.Type.Name {
				rootSchema = true
				break
			}
		}
	}
	if root && (row.Type == nil || strings.TrimSpace(row.Type.Description) == "") && (!rootSchema || strings.TrimSpace(s.Description) == "") {
		return "Explore the fields below.\n\nSelect a field, then press Space or Enter to add or remove it.\n\nUse Right/Left to expand or collapse nested branches."
	}
	var title string
	var sections []string
	add := func(text string) {
		if text = strings.TrimSpace(text); text != "" {
			sections = append(sections, text)
		}
	}
	if a := row.Argument; a != nil {
		title = a.Name + ": " + a.Type.String()
		if p := row.Parent; p != nil && p.Field != nil {
			title = p.Field.Name + "(" + title + ")"
		}
		add(a.Description)
		add(composerDeprecation(a.IsDeprecated, a.DeprecationReason))
		if a.DefaultValue != nil {
			add("Default: " + *a.DefaultValue)
		}
	} else if f := row.Field; f != nil {
		title = f.Name + ": " + f.Type.String()
		add(f.Description)
		add(composerDeprecation(f.IsDeprecated, f.DeprecationReason))
		var args []string
		for _, a := range f.Args {
			// Bare argument signatures already appear in the tree. Surface authored
			// documentation, defaults and deprecations here instead of repeating it.
			if strings.TrimSpace(a.Description) != "" || a.DefaultValue != nil || a.IsDeprecated {
				args = append(args, composerInputDocumentation(a))
			}
		}
		if len(args) > 0 {
			add("Arguments\n" + strings.Join(args, "\n\n"))
		}
	} else if t := row.Type; t != nil {
		title = t.Name
		if row.Parent == nil && row.Label != "" {
			title = row.Label
		}
		if row.Fragment != "" {
			title = "fragment " + row.Fragment + " on " + t.Name
		}
		if rootSchema && s.Description != t.Description {
			if description := strings.TrimSpace(s.Description); description != "" {
				add("Schema\n" + description)
			}
		}
	}
	if t := row.Type; t != nil && !composerBuiltinScalar(t) {
		if description := strings.TrimSpace(t.Description); description != "" {
			if row.Field != nil || row.Argument != nil {
				add(t.Name + "\n" + description)
			} else {
				add(description)
			}
		}
		if t.SpecifiedByURL != "" {
			add("Specification: " + t.SpecifiedByURL)
		}
		if t.IsOneOf != nil && *t.IsOneOf {
			add("Input constraint: @oneOf")
		}
		if len(t.InputFields) > 0 {
			fields := make([]string, 0, len(t.InputFields))
			for _, f := range t.InputFields {
				fields = append(fields, composerInputDocumentation(f))
			}
			add("Input fields\n" + strings.Join(fields, "\n\n"))
		}
		if len(t.EnumValues) > 0 {
			values := make([]string, 0, len(t.EnumValues))
			for _, v := range t.EnumValues {
				text := v.Name
				if description := strings.TrimSpace(v.Description); description != "" {
					text += "\n" + description
				}
				if deprecation := composerDeprecation(v.IsDeprecated, v.DeprecationReason); deprecation != "" {
					text += "\n" + deprecation
				}
				values = append(values, text)
			}
			add("Enum values\n" + strings.Join(values, "\n\n"))
		}
		related := func(heading string, refs []schema.TypeRef) {
			if len(refs) == 0 {
				return
			}
			names := make([]string, 0, len(refs))
			for _, ref := range refs {
				text := ref.Name
				if s != nil {
					if typ := s.Type(ref.Name); typ != nil && strings.TrimSpace(typ.Description) != "" {
						text += "\n" + strings.TrimSpace(typ.Description)
					}
				}
				names = append(names, text)
			}
			add(heading + "\n" + strings.Join(names, "\n\n"))
		}
		related("Implements", t.Interfaces)
		related("Possible types", t.PossibleTypes)
	}
	if len(sections) == 0 {
		sections = append(sections, "No schema documentation provided.")
	}
	if title != "" {
		sections = append([]string{title}, sections...)
	}
	return strings.Join(sections, "\n\n")
}

func composerBuiltinScalar(t *schema.Type) bool {
	if t.Kind != "SCALAR" {
		return false
	}
	switch t.Name {
	case "String", "Int", "Float", "Boolean", "ID":
		return true
	}
	return false
}
func composerDeprecation(deprecated bool, reason string) string {
	if !deprecated {
		return ""
	}
	if strings.TrimSpace(reason) == "" {
		return "Deprecated."
	}
	return "Deprecated: " + strings.TrimSpace(reason)
}
func composerInputDocumentation(a schema.InputValue) string {
	text := fmt.Sprintf("%s: %s", a.Name, a.Type.String())
	if a.DefaultValue != nil {
		text += " = " + *a.DefaultValue
	}
	if description := strings.TrimSpace(a.Description); description != "" {
		text += "\n" + description
	}
	if deprecation := composerDeprecation(a.IsDeprecated, a.DeprecationReason); deprecation != "" {
		text += "\n" + deprecation
	}
	return text
}
