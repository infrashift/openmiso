// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"errors"
	"reflect"
)

// errNullValue is the error for a JSON null in place of an object.
var errNullValue = errors.New("the body or a list item must not be null") // semscope: allow(NASA-P10-06) a constant error value

// refuseNull gives errNullValue when the decoded value out is a nil pointer, or
// when a list in it has a nil pointer. A nil pointer in a field is valid,
// because it shows that the request does not have the field.
func refuseNull(out any) error {
	// The values come from a JSON body or a decoded config entry, so they are
	// a finite tree. Each value goes into the list one time.
	pending := []reflect.Value{reflect.ValueOf(out)}
	for len(pending) > 0 {
		v := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if v.Kind() == reflect.Pointer && v.IsNil() {
			return errNullValue
		}
		pending = appendParts(pending, v)
	}
	return nil
}

// appendParts appends the values that v holds directly. These are the target of
// a pointer, the fields of a struct, or the items of a list or a map.
func appendParts(pending []reflect.Value, v reflect.Value) []reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		return append(pending, v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			pending = appendPresent(pending, v.Field(i))
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			pending = appendPresent(pending, v.MapIndex(key))
		}
	case reflect.Slice, reflect.Array:
		if !holdsPointers(v.Type().Elem()) {
			return pending
		}
		for i := range v.Len() {
			pending = append(pending, v.Index(i))
		}
	default:
	}
	return pending
}

// appendPresent appends v to pending, but not when v is a nil pointer.
func appendPresent(pending []reflect.Value, v reflect.Value) []reflect.Value {
	if v.Kind() == reflect.Pointer && v.IsNil() {
		return pending
	}
	return append(pending, v)
}

// holdsPointers tells if a list item of type t can have a pointer to check. It
// keeps the check fast for a list of bytes or strings.
func holdsPointers(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Struct, reflect.Map, reflect.Slice, reflect.Array:
		return true
	default:
		return false
	}
}
