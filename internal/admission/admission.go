// SPDX-License-Identifier: MPL-2.0

// Package admission checks a write to the KV store against a constraint in CUE
// (ADR-0030). A constraint uses a small part of CUE. CUE can use
// minutes for other parts, and nothing can stop it, so Compile refuses them.
package admission

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/parser"
)

// maxConstraintBytes is the maximum length of the text of a constraint.
const maxConstraintBytes = 4096

// writeSchema has the types of the fields of a write.
const writeSchema = "key: string\nvalue: string\nflags: uint64"

// Write is the data of a write that a constraint examines.
type Write struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Flags uint64 `json:"flags"`
}

// Constraint is a constraint that Compile accepted. Many goroutines can use it
// at the same time.
type Constraint struct {
	text string
}

// Compile checks the text of a constraint. It refuses a text that is not in the
// permitted part of CUE, and a text that no write can agree with.
func Compile(text string) (*Constraint, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("the constraint is empty")
	}
	if len(text) > maxConstraintBytes {
		return nil, fmt.Errorf("the constraint has %d bytes; the limit is %d", len(text), maxConstraintBytes)
	}
	file, err := parser.ParseFile("constraint", text)
	if err != nil {
		return nil, fmt.Errorf("the constraint must be CUE: %w", err)
	}
	if err := checkSyntax(file); err != nil {
		return nil, err
	}
	ctx := cuecontext.New()
	if err := unify(ctx, text, ctx.CompileString(writeSchema)).Validate(); err != nil {
		return nil, fmt.Errorf("no write can agree with the constraint: %w", err)
	}
	return &Constraint{text: text}, nil
}

// Check gives an error if the write does not agree with the constraint. The
// error does not contain the value, because the value can be a secret.
func (c *Constraint) Check(w *Write) error {
	// CUE changes bytes that are not UTF-8, so it examines another value.
	if !utf8.ValidString(w.Value) || !utf8.ValidString(w.Key) {
		return errors.New("the key and the value must be UTF-8 text")
	}
	// A CUE context is not for many goroutines and it keeps its values, so
	// each check has its own context.
	ctx := cuecontext.New()
	result := unify(ctx, c.text, ctx.Encode(w))
	if result.Validate(cue.Concrete(true)) == nil {
		return nil
	}
	for _, field := range []string{fieldKey, fieldValue, fieldFlags} {
		if result.LookupPath(cue.ParsePath(field)).Err() != nil {
			return fmt.Errorf("the field %q does not agree with the constraint", field)
		}
	}
	return errors.New("the write does not agree with the constraint")
}

// unify gives the write together with the constraint. The names in the
// constraint refer to the fields of the write.
func unify(ctx *cue.Context, text string, write cue.Value) cue.Value {
	return ctx.CompileString(text, cue.Scope(write)).Unify(write)
}
