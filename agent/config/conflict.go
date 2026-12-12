// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/infrashift/openmiso/lib/assert"
)

// maxConflictSteps is the largest number of values that conflicts compares.
// A configuration has far fewer values. The limit stops the walk if a cycle
// occurs.
const maxConflictSteps = 1 << 20

// conflictItem is one pair of values that conflicts must compare. set is true
// when both sources set the values, because the values are behind a pointer,
// an interface or a map key. A zero value that a source sets can conflict.
type conflictItem struct {
	path string
	a, b reflect.Value
	set  bool
}

// conflicts returns the keys that the two configurations both set to
// different values. The builder uses it to compare the auto-config source
// with the unified user sources (ADR-0008). A key that only one of them sets
// is not a conflict. conflicts sorts the result.
func conflicts(a, b *Config) ([]string, error) {
	assert.That(a != nil && b != nil, "conflicts needs two configurations")
	stack := []conflictItem{{a: reflect.ValueOf(*a), b: reflect.ValueOf(*b)}}
	var out []string
	for steps := 0; len(stack) > 0; steps++ {
		if steps >= maxConflictSteps {
			return nil, fmt.Errorf("the configuration has more than %d values", maxConflictSteps)
		}
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		next, conflict := compareValues(item)
		if conflict {
			out = append(out, item.path)
		}
		stack = append(stack, next...)
	}
	sort.Strings(out)
	return out, nil
}

// compareValues compares one pair of values. It returns the pairs inside the
// values that need a comparison, and true if the pair is a conflict.
func compareValues(item conflictItem) ([]conflictItem, bool) {
	a, b := item.a, item.b
	assert.That(a.Type() == b.Type(), "compareValues needs two values of one type")
	switch a.Kind() {
	case reflect.Pointer, reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return nil, false
		}
		return []conflictItem{{path: item.path, a: a.Elem(), b: b.Elem(), set: true}}, false
	case reflect.Struct:
		return structFields(item), false
	case reflect.Map:
		return mapEntries(item), false
	case reflect.Slice:
		if a.Len() == 0 || b.Len() == 0 {
			return nil, false
		}
		return nil, !reflect.DeepEqual(a.Interface(), b.Interface())
	default:
		if !item.set && (a.IsZero() || b.IsZero()) {
			return nil, false
		}
		return nil, !reflect.DeepEqual(a.Interface(), b.Interface())
	}
}

// structFields returns the exported fields of two structs as pairs. It skips
// the fields that no configuration file can set.
func structFields(item conflictItem) []conflictItem {
	t := item.a.Type()
	out := make([]conflictItem, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("mapstructure")
		if !f.IsExported() || tag == "-" {
			continue
		}
		name, opts, hasOpts := strings.Cut(tag, ",")
		path := item.path
		if !hasOpts || opts != "squash" {
			path = joinPath(item.path, name, f.Name)
		}
		out = append(out, conflictItem{path: path, a: item.a.Field(i), b: item.b.Field(i)})
	}
	return out
}

// mapEntries returns the entries with a key in both maps as pairs.
func mapEntries(item conflictItem) []conflictItem {
	if item.a.Len() == 0 || item.b.Len() == 0 {
		return nil
	}
	out := make([]conflictItem, 0, item.a.Len())
	iter := item.a.MapRange()
	for iter.Next() {
		other := item.b.MapIndex(iter.Key())
		if !other.IsValid() {
			continue
		}
		path := fmt.Sprintf("%s[%v]", item.path, iter.Key().Interface())
		out = append(out, conflictItem{path: path, a: iter.Value(), b: other, set: true})
	}
	return out
}

// joinPath adds a key to a path. It uses the field name when the field has
// no mapstructure name.
func joinPath(path, name, field string) string {
	if name == "" {
		name = strings.ToLower(field)
	}
	if path == "" {
		return name
	}
	return path + "." + name
}

// secretConflicts returns the _file keys of the user configuration that give
// a secret that auto-config also gives.
func secretConflicts(auto, user *Config) []string {
	assert.That(auto != nil && user != nil, "secretConflicts needs two configurations")
	pairs := []struct {
		key        string
		file, auto *string
	}{
		{"acl.tokens.initial_management_file", user.ACL.Tokens.InitialManagementFile, auto.Secrets.InitialManagementToken},
		{"acl.tokens.agent_recovery_file", user.ACL.Tokens.AgentRecoveryFile, auto.Secrets.AgentRecoveryToken},
		{"acl.tokens.replication_file", user.ACL.Tokens.ReplicationFile, auto.Secrets.ReplicationToken},
		{"acl.tokens.default_file", user.ACL.Tokens.DefaultFile, auto.Secrets.DefaultToken},
		{"acl.tokens.agent_file", user.ACL.Tokens.AgentFile, auto.Secrets.AgentToken},
		{"encrypt_file", user.EncryptKeyFile, auto.Secrets.EncryptKey},
	}
	var out []string
	for _, p := range pairs {
		if stringVal(p.file) != "" && stringVal(p.auto) != "" {
			out = append(out, p.key)
		}
	}
	return out
}
