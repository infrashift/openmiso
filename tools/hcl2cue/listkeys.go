// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hcl2cue

import (
	"fmt"

	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/format"
	"cuelang.org/go/cue/parser"
)

// ListKeys changes the CUE text src: the struct value of each field with a
// label in keys becomes a list with that struct. The HCL decoder made a list
// of one map for a block, so a block for a list field needs this change in
// CUE.
func ListKeys(src string, keys []string) (string, error) {
	set := map[string]bool{}
	for _, k := range keys {
		set[k] = true
	}
	f, err := parser.ParseFile("text", src, parser.ParseComments)
	if err != nil {
		return "", err
	}
	changed := false
	ast.Walk(f, func(n ast.Node) bool {
		field, ok := n.(*ast.Field)
		if !ok {
			return true
		}
		name, _, err := ast.LabelName(field.Label)
		if err != nil || !set[name] {
			return true
		}
		if st, ok := field.Value.(*ast.StructLit); ok {
			field.Value = &ast.ListLit{Elts: []ast.Expr{st}}
			changed = true
		}
		return true
	}, nil)
	if !changed {
		return src, nil
	}
	out, err := format.Node(f)
	if err != nil {
		return "", fmt.Errorf("format the CUE: %w", err)
	}
	return string(out), nil
}
