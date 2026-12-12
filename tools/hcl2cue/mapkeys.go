// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hcl2cue

import (
	"errors"
	"fmt"

	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/format"
	cuelit "cuelang.org/go/cue/literal"
	"cuelang.org/go/cue/parser"
	"cuelang.org/go/cue/token"
)

// mapLabel returns the label of the map for a top-level label that MapKeys
// changes, and false for another label.
func mapLabel(name string) (string, bool) {
	switch name {
	case "services", "service":
		return "services", true
	case "checks", "check":
		return "checks", true
	default:
		return "", false
	}
}

// MapKeys changes the CUE text src of an agent configuration to the map form
// of ADR-0008. A top-level services or checks list becomes a struct with one
// field for each item. A top-level service or check struct becomes a services
// or checks struct with one field. The label of the field is the id of the
// item, or its name when it has no id. MapKeys removes the id field, and the
// name field when it is equal to the label, because the agent gets them from
// the label. A services or checks field in a service stays as it is. A text
// with a top-level kind field is a config entry, and MapKeys does not change
// it.
func MapKeys(src string) (string, error) {
	f, err := parser.ParseFile("text", src, parser.ParseComments)
	if err != nil {
		return "", err
	}
	if hasKind(f) {
		return src, nil
	}
	changed := false
	for _, d := range f.Decls {
		field, ok := d.(*ast.Field)
		if !ok {
			continue
		}
		name, _, err := ast.LabelName(field.Label)
		if err != nil {
			continue
		}
		to, ok := mapLabel(name)
		if !ok {
			continue
		}
		done, err := mapField(field, name, to)
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		changed = changed || done
	}
	if !changed {
		return src, nil
	}
	out, err := format.Node(f)
	if err != nil {
		return "", fmt.Errorf("format the CUE: %w", err)
	}
	return string(out), nil
}

// hasKind reports whether the file f has a top-level kind field.
func hasKind(f *ast.File) bool {
	for _, d := range f.Decls {
		field, ok := d.(*ast.Field)
		if !ok {
			continue
		}
		if name, _, err := ast.LabelName(field.Label); err == nil && (name == "kind" || name == "Kind") {
			return true
		}
	}
	return false
}

// mapField changes the value of field to the map form, and its label from
// name to to. It returns false when the value has the map form.
func mapField(field *ast.Field, name, to string) (bool, error) {
	var items []*ast.StructLit
	switch v := field.Value.(type) {
	case *ast.ListLit:
		for _, e := range v.Elts {
			st, ok := e.(*ast.StructLit)
			if !ok {
				return false, errors.New("an item of the list is not a struct")
			}
			items = append(items, st)
		}
	case *ast.StructLit:
		if name == to {
			return false, nil
		}
		items = []*ast.StructLit{v}
	default:
		return false, errors.New("the value is not a list or a struct")
	}
	m := &ast.StructLit{}
	for _, st := range items {
		key, err := itemKey(st)
		if err != nil {
			return false, err
		}
		ast.SetRelPos(st, token.Blank)
		item := &ast.Field{Label: ast.NewStringLabel(key), Value: st}
		if len(items) > 1 {
			ast.SetRelPos(item, token.Newline)
		}
		m.Elts = append(m.Elts, item)
	}
	field.Label = ast.NewIdent(to)
	field.Value = m
	return true, nil
}

// itemKey returns the label of the item st: its id, or its name when it has
// no id. It removes the fields that the label replaces.
func itemKey(st *ast.StructLit) (string, error) {
	id, idAt := stringField(st, "id")
	name, nameAt := stringField(st, "name")
	key := id
	if idAt < 0 {
		key = name
	}
	if idAt < 0 && nameAt < 0 {
		return "", errors.New("an item has no id and no name with a string value")
	}
	keep := st.Elts[:0]
	for i, e := range st.Elts {
		if i == idAt || (i == nameAt && name == key) {
			continue
		}
		keep = append(keep, e)
	}
	st.Elts = keep
	return key, nil
}

// stringField returns the string value of the field label of st and its
// index. The index is -1 when st has no such field with a string value.
func stringField(st *ast.StructLit, label string) (string, int) {
	for i, e := range st.Elts {
		f, ok := e.(*ast.Field)
		if !ok {
			continue
		}
		n, _, err := ast.LabelName(f.Label)
		if err != nil || n != label {
			continue
		}
		lit, ok := f.Value.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return "", -1
		}
		s, err := cuelit.Unquote(lit.Value)
		if err != nil {
			return "", -1
		}
		return s, i
	}
	return "", -1
}
