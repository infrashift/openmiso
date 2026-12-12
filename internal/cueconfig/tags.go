// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package cueconfig

import (
	"fmt"
	"strconv"
	"strings"

	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/token"
)

// maxTags is the maximum count of tags.
const maxTags = 256

// parseTags returns the map of the tags. Each tag has the form key=value. A
// key that is not a CUE identifier, or a key that comes two times, is an
// error.
func parseTags(tags []string) (map[string]string, error) {
	if len(tags) > maxTags {
		return nil, fmt.Errorf("%d tags; the limit is %d", len(tags), maxTags)
	}
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		k, v, ok := strings.Cut(t, "=")
		if !ok || !ast.IsValidIdent(k) {
			return nil, fmt.Errorf("the tag %q must have the form key=value", t)
		}
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("the tag %q comes two times", k)
		}
		out[k] = v
	}
	return out, nil
}

// applyTags unifies the value of each field of f that has a @tag(key)
// attribute with the value of the key in values. It adds each declared key
// to used. The attribute can give the type of the value: @tag(key,type=int).
// The types are string (the default), int, number and bool.
func applyTags(f *ast.File, values map[string]string, used map[string]bool) error {
	var err error
	ast.Walk(f, func(n ast.Node) bool {
		field, ok := n.(*ast.Field)
		if !ok || err != nil {
			return err == nil
		}
		for _, a := range field.Attrs {
			if e := applyTag(field, a, values, used); e != nil {
				err = e
				return false
			}
		}
		return true
	}, nil)
	return err
}

// applyTag applies the attribute a of field, when a is a @tag attribute.
func applyTag(field *ast.Field, a *ast.Attribute, values map[string]string, used map[string]bool) error {
	name, body := a.Split()
	if name != "tag" {
		return nil
	}
	parts := strings.Split(body, ",")
	key := strings.TrimSpace(parts[0])
	typ := "string"
	for _, p := range parts[1:] {
		opt, val, found := strings.Cut(strings.TrimSpace(p), "=")
		if !found || opt != "type" {
			return fmt.Errorf("%s: the @tag option %q is not supported", a.Pos(), opt)
		}
		typ = val
	}
	if !ast.IsValidIdent(key) {
		return fmt.Errorf("%s: the @tag key %q is not a CUE identifier", a.Pos(), key)
	}
	used[key] = true
	v, ok := values[key]
	if !ok {
		return nil
	}
	lit, err := tagLiteral(key, typ, v)
	if err != nil {
		return err
	}
	field.Value = ast.NewBinExpr(token.AND, field.Value, lit)
	return nil
}

// tagLiteral returns the CUE literal of the value v of the tag key with the
// type typ.
func tagLiteral(key, typ, v string) (ast.Expr, error) {
	switch typ {
	case "string":
		return ast.NewString(v), nil
	case "int":
		if _, err := strconv.ParseInt(v, 10, 64); err != nil {
			return nil, fmt.Errorf("the tag %q must be an int: %q", key, v)
		}
		return &ast.BasicLit{Kind: token.INT, Value: v}, nil
	case "number":
		if _, err := strconv.ParseFloat(v, 64); err != nil {
			return nil, fmt.Errorf("the tag %q must be a number: %q", key, v)
		}
		return &ast.BasicLit{Kind: token.FLOAT, Value: v}, nil
	case "bool":
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("the tag %q must be a bool: %q", key, v)
		}
		return ast.NewBool(b), nil
	default:
		return nil, fmt.Errorf("the tag %q has the type %q; use string, int, number or bool", key, typ)
	}
}
