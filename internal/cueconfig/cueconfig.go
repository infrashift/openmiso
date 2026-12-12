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
	"cuelang.org/go/cue/cuecontext"
	cueerrors "cuelang.org/go/cue/errors"

	"github.com/infrashift/openmiso/lib/assert"
)

// maxDepth is the maximum depth of nested structs and lists.
const maxDepth = 64

// DecodeMap compiles the CUE text src and returns its value as a map. Each
// value must be concrete. An integer becomes an int, a number with a decimal
// point becomes a float64, a struct becomes a map[string]interface{} and a list
// becomes a []interface{}. The name goes in the error text.
func DecodeMap(name, src string) (map[string]interface{}, error) {
	return UnifyMap(name, []Text{{Name: name, Data: src}})
}

// Text is a named CUE or JSON text.
type Text struct {
	Name string
	Data string
}

// maxTexts is the maximum count of texts that UnifyMap unifies.
const maxTexts = 4096

// UnifyMap compiles each text, unifies the values and returns the result as a
// map, as DecodeMap does. Two texts that give different values to one field
// are a conflict, and the error gives the position in each text. No text
// overrides another. The name goes in the error text when the result is not
// a struct.
func UnifyMap(name string, texts []Text) (map[string]interface{}, error) {
	if len(texts) > maxTexts {
		return nil, fmt.Errorf("%s: %d texts; the limit is %d", name, len(texts), maxTexts)
	}
	ctx := cuecontext.New()
	if len(texts) == 0 {
		return concreteMap(name, ctx.CompileString("{}"))
	}
	var v cue.Value
	for i, t := range texts {
		tv := ctx.CompileString(t.Data, cue.Filename(t.Name))
		if err := tv.Err(); err != nil {
			return nil, fmt.Errorf("the text must be CUE or JSON: %s", details(err))
		}
		if i == 0 {
			v = tv
			continue
		}
		v = v.Unify(tv)
	}
	return concreteMap(name, v)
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
	out, err := toGo(v, 0)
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
func toGo(v cue.Value, depth int) (interface{}, error) {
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
		return structToGo(v, depth)
	case cue.ListKind:
		return listToGo(v, depth)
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
		return nil, fmt.Errorf("%s: the value of kind %s is not concrete", v.Pos(), v.Kind())
	}
}

// structToGo returns the map of the fields of the CUE struct v.
//
// semscope: allow(NASA-P10-01) the CUE value is finite and maxDepth stops the recursion
func structToGo(v cue.Value, depth int) (interface{}, error) {
	it, err := v.Fields()
	if err != nil {
		return nil, err
	}
	m := map[string]interface{}{}
	for it.Next() {
		val, err := toGo(it.Value(), depth+1)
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
func listToGo(v cue.Value, depth int) (interface{}, error) {
	it, err := v.List()
	if err != nil {
		return nil, err
	}
	out := []interface{}{}
	for it.Next() {
		val, err := toGo(it.Value(), depth+1)
		if err != nil {
			return nil, err
		}
		out = append(out, val)
	}
	return out, nil
}
