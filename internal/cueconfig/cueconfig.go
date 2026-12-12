// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package cueconfig reads configuration text in CUE (ADR-0007). CUE also
// reads JSON, so one reader accepts both.
package cueconfig

import (
	"errors"
	"fmt"
	"strings"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/cuecontext"
	cueerrors "cuelang.org/go/cue/errors"
	"cuelang.org/go/cue/format"
	"cuelang.org/go/cue/parser"

	"github.com/infrashift/openmiso/lib/assert"
)

// maxDepth is the maximum depth of nested structs and lists.
const maxDepth = 64

// DecodeMap compiles the CUE text src and returns its value as a map. Each
// value must be concrete. An integer becomes an int, a number with a decimal
// point becomes a float64, a struct becomes a map[string]interface{} and a list
// becomes a []interface{}. The name goes in the error text.
func DecodeMap(name, src string) (map[string]interface{}, error) {
	return UnifyMap(name, []Text{{Name: name, Data: src}}, nil)
}

// Text is a named CUE or JSON text.
type Text struct {
	Name string
	Data string
}

// maxTexts is the maximum count of texts that Unify unifies.
const maxTexts = 4096

// UnifyMap unifies the texts with the tags, as Unify does, and returns the
// result as a map, as DecodeMap does.
func UnifyMap(name string, texts []Text, tags []string) (map[string]interface{}, error) {
	v, err := Unify(name, texts, tags)
	if err != nil {
		return nil, err
	}
	return concreteMap(name, v)
}

// UnifyText unifies the texts with the tags, as Unify does, and returns the
// result as CUE text. Each value is concrete, and UnifyText uses each default.
func UnifyText(name string, texts []Text, tags []string) (string, error) {
	v, err := Unify(name, texts, tags)
	if err != nil {
		return "", err
	}
	if err = v.Validate(cue.Concrete(true)); err != nil {
		return "", errors.New(details(err))
	}
	node := v.Syntax(cue.Final(), cue.Concrete(true))
	if st, ok := node.(*ast.StructLit); ok {
		node = &ast.File{Decls: st.Elts}
	}
	out, err := format.Node(node)
	if err != nil {
		return "", fmt.Errorf("%s: format the CUE: %w", name, err)
	}
	return string(out), nil
}

// Unify compiles each text, sets the value of each field with a @tag
// attribute from tags, and unifies the values. A tag has the form key=value.
// Two texts that give different values to one field are a conflict, and the
// error gives the position in each text. No text overrides another. A tag
// that no text declares is an error.
func Unify(name string, texts []Text, tags []string) (cue.Value, error) {
	if len(texts) > maxTexts {
		return cue.Value{}, fmt.Errorf("%s: %d texts; the limit is %d", name, len(texts), maxTexts)
	}
	values, err := parseTags(tags)
	if err != nil {
		return cue.Value{}, err
	}
	ctx := cuecontext.New()
	v := ctx.CompileString("{}")
	used := map[string]bool{}
	for i, t := range texts {
		f, err := parser.ParseFile(t.Name, t.Data, parser.ParseComments)
		if err != nil {
			return cue.Value{}, fmt.Errorf("the text must be CUE or JSON: %s", details(err))
		}
		if err := applyTags(f, values, used); err != nil {
			return cue.Value{}, fmt.Errorf("%s: %w", t.Name, err)
		}
		tv := ctx.BuildFile(f)
		if err := tv.Err(); err != nil {
			return cue.Value{}, fmt.Errorf("the text must be CUE or JSON: %s", details(err))
		}
		if i == 0 {
			v = tv
			continue
		}
		v = v.Unify(tv)
	}
	for k := range values {
		if !used[k] {
			return cue.Value{}, fmt.Errorf("the tag %q is not declared in a configuration file", k)
		}
	}
	return v, nil
}

// concreteMap returns the value v as a map. Each value of v must be concrete.
func concreteMap(name string, v cue.Value) (map[string]interface{}, error) {
	if err := v.Err(); err != nil {
		return nil, errors.New(details(err))
	}
	if err := v.Validate(cue.Concrete(true)); err != nil {
		return nil, errors.New(details(err))
	}
	if v.IncompleteKind() != cue.StructKind {
		return nil, fmt.Errorf("%s: the top level must be a struct, not %s", name, v.IncompleteKind())
	}
	out, err := decoder{}.toGo(v, 0)
	if err != nil {
		return nil, err
	}
	m, ok := out.(map[string]interface{})
	assert.That(ok, "cueconfig: a struct must decode to a map")
	return m, nil
}

// errIncomplete marks a value that is not concrete.
var errIncomplete = errors.New("not concrete") // semscope: allow(NASA-P10-06) a sentinel error

// decoder changes a CUE value to Go values. With partial, it leaves out each
// value that is not concrete.
type decoder struct {
	partial bool
}

// PartialMap compiles the CUE text src, sets the fields with a @tag attribute
// from tags, and returns the concrete values as a map. It leaves out each
// value that is not concrete, and it accepts a tag that src does not declare.
// Use it to check one text before Unify unifies it with other texts.
func PartialMap(name, src string, tags []string) (map[string]interface{}, error) {
	values, err := parseTags(tags)
	if err != nil {
		return nil, err
	}
	f, err := parser.ParseFile(name, src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("the text must be CUE or JSON: %s", details(err))
	}
	if err = applyTags(f, values, map[string]bool{}); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	v := cuecontext.New().BuildFile(f)
	if err = v.Err(); err != nil {
		return nil, fmt.Errorf("the text must be CUE or JSON: %s", details(err))
	}
	if v.IncompleteKind() != cue.StructKind {
		return nil, fmt.Errorf("%s: the top level must be a struct, not %s", name, v.IncompleteKind())
	}
	out, err := decoder{partial: true}.toGo(v, 0)
	if err != nil {
		return nil, err
	}
	m, ok := out.(map[string]interface{})
	assert.That(ok, "cueconfig: a struct must decode to a map")
	return m, nil
}

// details returns the text of a CUE error with the position of each part.
func details(err error) string {
	return strings.TrimSpace(cueerrors.Details(err, nil))
}

// toGo returns the Go value of the concrete CUE value v.
//
// semscope: allow(NASA-P10-01) the CUE value is finite and maxDepth stops the recursion
func (d decoder) toGo(v cue.Value, depth int) (interface{}, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("%s: the value is more than %d levels deep", v.Pos(), maxDepth)
	}
	// A field with a default (*x | y) and no other concrete value gets the
	// default.
	if d, ok := v.Default(); ok {
		v = d
	}
	switch v.Kind() {
	case cue.StructKind:
		return d.structToGo(v, depth)
	case cue.ListKind:
		return d.listToGo(v, depth)
	case cue.IntKind:
		i, err := v.Int64()
		if err != nil {
			return nil, err
		}
		return int(i), nil
	case cue.FloatKind:
		return v.Float64()
	case cue.StringKind:
		return v.String()
	case cue.BoolKind:
		return v.Bool()
	case cue.NullKind:
		return nil, nil
	case cue.BytesKind:
		return v.Bytes()
	default:
		// DecodeMap checks that each value is concrete, so no other kind gets
		// here.
		return nil, fmt.Errorf("%s: the value of kind %s is %w", v.Pos(), v.Kind(), errIncomplete)
	}
}

// structToGo returns the map of the fields of the CUE struct v.
//
// semscope: allow(NASA-P10-01) the CUE value is finite and maxDepth stops the recursion
func (d decoder) structToGo(v cue.Value, depth int) (interface{}, error) {
	it, err := v.Fields()
	if err != nil {
		return nil, err
	}
	m := map[string]interface{}{}
	for it.Next() {
		val, err := d.toGo(it.Value(), depth+1)
		if d.partial && errors.Is(err, errIncomplete) {
			continue
		}
		if err != nil {
			return nil, err
		}
		m[it.Selector().Unquoted()] = val
	}
	return m, nil
}

// listToGo returns the slice of the elements of the CUE list v.
//
// semscope: allow(NASA-P10-01) the CUE value is finite and maxDepth stops the recursion
func (d decoder) listToGo(v cue.Value, depth int) (interface{}, error) {
	it, err := v.List()
	if err != nil {
		return nil, err
	}
	out := []interface{}{}
	for it.Next() {
		val, err := d.toGo(it.Value(), depth+1)
		if d.partial && errors.Is(err, errIncomplete) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, val)
	}
	return out, nil
}
