// SPDX-License-Identifier: MPL-2.0

package cueconfig

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"cuelang.org/go/cue"
)

// maxNodes is the maximum count of values that checkKeys visits.
const maxNodes = 1 << 20

// node is a CUE value, its key and the Go type that it decodes into. The key
// has the form services[web].port or segments[0].name.
type node struct {
	key string
	v   cue.Value
	t   reflect.Type
}

// checkKeys compares each key of v with the JSON names of the Go type of out.
// The CUE decoder ignores a key that the type does not have, and it ignores
// the case of a key. So a misspelled key has no effect and gives no error.
// checkKeys refuses these keys, and it reports all of them. It uses a stack,
// not recursion.
func checkKeys(v cue.Value, out any) error {
	var errs []error
	stack := []node{{v: v, t: reflect.TypeOf(out)}}
	for n := 0; len(stack) > 0; n++ {
		if n >= maxNodes {
			return fmt.Errorf("the configuration has more than %d values", maxNodes)
		}
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		next, bad := children(top)
		errs = append(errs, bad...)
		// The stack gives the last item first, so add the items in reverse.
		for i := len(next) - 1; i >= 0; i-- {
			stack = append(stack, next[i])
		}
	}
	return errors.Join(errs...)
}

// children returns the values inside nd that checkKeys must also check, and an
// error for each key of nd that its type does not have.
func children(nd node) ([]node, []error) {
	t := nd.t
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Interface {
		return nil, nil
	}
	if nd.v.IsNull() {
		return nil, []error{keyError(nd.v, fmt.Sprintf("the config key %s is null: remove the key to use the default", nd.key))}
	}
	if decodesItself(t) {
		return nil, nil
	}
	switch t.Kind() {
	case reflect.Struct:
		return structChildren(nd, t)
	case reflect.Map:
		return mapChildren(nd, t.Elem()), nil
	case reflect.Slice, reflect.Array:
		return listChildren(nd, t.Elem()), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		// The CUE decoder gives no key and no position for this error.
		if _, err := nd.v.Uint64(); err != nil && nd.v.Kind() == cue.IntKind {
			return nil, []error{keyError(nd.v, fmt.Sprintf("the config key %s must be from 0 to 2^64-1", nd.key))}
		}
		return nil, nil
	default:
		return nil, nil
	}
}

// decodesItself reports whether a value of t decodes with its own method.
func decodesItself(t reflect.Type) bool {
	p := reflect.PointerTo(t)
	return p.Implements(reflect.TypeFor[json.Unmarshaler]()) ||
		p.Implements(reflect.TypeFor[encoding.TextUnmarshaler]())
}

// structChildren checks the keys of the struct nd against the struct type t.
// When nd is not a struct, the CUE decoder gives the error.
func structChildren(nd node, t reflect.Type) ([]node, []error) {
	it, err := nd.v.Fields()
	if err != nil {
		return nil, nil
	}
	fields := jsonFields(t)
	var out []node
	var errs []error
	for it.Next() {
		label := it.Selector().Unquoted()
		key := label
		if nd.key != "" {
			key = nd.key + "." + label
		}
		ft, ok := fields[label]
		if !ok {
			errs = append(errs, unknownKey(it.Value(), key, label, fields))
			continue
		}
		out = append(out, node{key: key, v: it.Value(), t: ft})
	}
	return out, errs
}

// unknownKey returns the error for a key that no field has. The error gives the
// correct key when a field name differs only in the case or in the underscores.
// A field can also hold the path of a file with the value, for example
// encrypt_file for encrypt. Then the error gives the key of that field.
func unknownKey(v cue.Value, key, label string, fields map[string]reflect.Type) error {
	msg := "invalid config key " + key
	if _, ok := fields[label+"_file"]; ok {
		return keyError(v, fmt.Sprintf("%s: the value comes only from a file, use %s_file", msg, key))
	}
	plain := strings.ReplaceAll(label, "_", "")
	for name := range fields {
		if strings.EqualFold(strings.ReplaceAll(name, "_", ""), plain) {
			return keyError(v, fmt.Sprintf("%s: use %s", msg, strings.TrimSuffix(key, label)+name))
		}
	}
	return keyError(v, msg)
}

// keyError returns an error with the position of v, when v has a position.
func keyError(v cue.Value, msg string) error {
	if pos := v.Pos(); pos.IsValid() {
		return fmt.Errorf("%s: %s", pos, msg)
	}
	return errors.New(msg)
}

// mapChildren returns each item of the map nd with the type elem. When nd is
// not a struct, the CUE decoder gives the error.
func mapChildren(nd node, elem reflect.Type) []node {
	it, err := nd.v.Fields()
	if err != nil {
		return nil
	}
	var out []node
	for it.Next() {
		out = append(out, node{key: nd.key + "[" + it.Selector().Unquoted() + "]", v: it.Value(), t: elem})
	}
	return out
}

// listChildren returns each item of the list nd with the type elem. When nd is
// not a list, the CUE decoder gives the error.
func listChildren(nd node, elem reflect.Type) []node {
	it, err := nd.v.List()
	if err != nil {
		return nil
	}
	var out []node
	for i := 0; it.Next(); i++ {
		out = append(out, node{key: fmt.Sprintf("%s[%d]", nd.key, i), v: it.Value(), t: elem})
	}
	return out
}

// jsonFields returns the JSON name and the type of each field of the struct
// type t. It also adds the fields of each embedded struct with no JSON name.
func jsonFields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	queue := []reflect.Type{t}
	for i := 0; i < len(queue) && i < maxNodes; i++ {
		st := queue[i]
		for j := range st.NumField() {
			sf := st.Field(j)
			name := strings.Split(sf.Tag.Get("json"), ",")[0]
			if sf.Anonymous && name == "" && sf.Type.Kind() == reflect.Struct {
				queue = append(queue, sf.Type)
				continue
			}
			addField(out, &sf, name)
		}
	}
	return out
}

// addField adds the field f with the JSON name to out. A field that JSON does
// not use, or a name that out has, changes nothing.
func addField(out map[string]reflect.Type, f *reflect.StructField, name string) {
	if !f.IsExported() || name == "-" {
		return
	}
	if name == "" {
		name = f.Name
	}
	if _, dup := out[name]; !dup {
		out[name] = f.Type
	}
}
