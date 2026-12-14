// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package flags contains the flag types and the help text helpers of the
// commands.
package flags

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"time"

	"github.com/go-viper/mapstructure/v2"
)

// The *Value types of this file are flag.Value types. They also tell if the
// user set them. So a configuration structure with pointers
// can merge them correctly.

// ConfigDecodeHook returns the hook that mapstructure needs to decode into the
// *Value types of this file.
func ConfigDecodeHook() mapstructure.DecodeHookFunc {
	return mapstructure.ComposeDecodeHookFunc(
		BoolToBoolValueFunc(),
		StringToDurationValueFunc(),
		StringToStringValueFunc(),
		Float64ToUintValueFunc(),
	)
}

// BoolValue is a flag value that knows if the user set it.
type BoolValue struct {
	v *bool
}

// IsBoolFlag is an optional method of the flag.Value interface. When it
// returns true, the flag package parses the flag as a bool flag.
func (b *BoolValue) IsBoolFlag() bool {
	return true
}

// Merge writes this value over onto if the user set the value.
func (b *BoolValue) Merge(onto *bool) {
	if b.v != nil {
		*onto = *b.v
	}
}

// Set implements the flag.Value interface.
func (b *BoolValue) Set(v string) error {
	if b.v == nil {
		b.v = new(bool)
	}
	var err error
	*b.v, err = strconv.ParseBool(v)
	return err
}

// String implements the flag.Value interface.
func (b *BoolValue) String() string {
	var current bool
	if b.v != nil {
		current = *b.v
	}
	return fmt.Sprintf("%v", current)
}

// BoolToBoolValueFunc returns a mapstructure hook. The hook changes a
// bool that goes into a BoolValue to a BoolValue.
func BoolToBoolValueFunc() mapstructure.DecodeHookFunc {
	return func(
		f reflect.Type,
		t reflect.Type,
		data interface{},
	) (interface{}, error) {
		if f.Kind() != reflect.Bool {
			return data, nil
		}

		val := BoolValue{}
		if t != reflect.TypeOf(val) {
			return data, nil
		}

		b, ok := data.(bool)
		if !ok {
			return nil, fmt.Errorf("expected a bool, got %T", data)
		}
		val.v = &b
		return val, nil
	}
}

// DurationValue is a flag value that knows if the user set it.
type DurationValue struct {
	v *time.Duration
}

// Merge writes this value over onto if the user set the value.
func (d *DurationValue) Merge(onto *time.Duration) {
	if d.v != nil {
		*onto = *d.v
	}
}

// Set implements the flag.Value interface.
func (d *DurationValue) Set(v string) error {
	if d.v == nil {
		d.v = new(time.Duration)
	}
	var err error
	*d.v, err = time.ParseDuration(v)
	return err
}

// String implements the flag.Value interface.
func (d *DurationValue) String() string {
	var current time.Duration
	if d.v != nil {
		current = *d.v
	}
	return current.String()
}

// StringToDurationValueFunc returns a mapstructure hook. The hook changes a
// string that goes into a DurationValue to a DurationValue.
func StringToDurationValueFunc() mapstructure.DecodeHookFunc {
	return func(
		f reflect.Type,
		t reflect.Type,
		data interface{},
	) (interface{}, error) {
		if f.Kind() != reflect.String {
			return data, nil
		}

		val := DurationValue{}
		if t != reflect.TypeOf(val) {
			return data, nil
		}
		str, ok := data.(string)
		if !ok {
			return nil, fmt.Errorf("expected a string, got %T", data)
		}
		if err := val.Set(str); err != nil {
			return nil, err
		}
		return val, nil
	}
}

// StringValue is a flag value that knows if the user set it.
type StringValue struct {
	v *string
}

// Merge writes this value over onto if the user set the value.
func (s *StringValue) Merge(onto *string) {
	if s.v != nil {
		*onto = *s.v
	}
}

// Set implements the flag.Value interface.
func (s *StringValue) Set(v string) error {
	if s.v == nil {
		s.v = new(string)
	}
	*s.v = v
	return nil
}

// String implements the flag.Value interface.
func (s *StringValue) String() string {
	var current string
	if s.v != nil {
		current = *s.v
	}
	return current
}

// StringToStringValueFunc returns a mapstructure hook. The hook changes a
// string that goes into a StringValue to a StringValue.
func StringToStringValueFunc() mapstructure.DecodeHookFunc {
	return func(
		f reflect.Type,
		t reflect.Type,
		data interface{},
	) (interface{}, error) {
		if f.Kind() != reflect.String {
			return data, nil
		}

		val := StringValue{}
		if t != reflect.TypeOf(val) {
			return data, nil
		}
		str, ok := data.(string)
		if !ok {
			return nil, fmt.Errorf("expected a string, got %T", data)
		}
		val.v = &str
		return val, nil
	}
}

// UintValue is a flag value that knows if the user set it.
type UintValue struct {
	v *uint
}

// Merge writes this value over onto if the user set the value.
func (u *UintValue) Merge(onto *uint) {
	if u.v != nil {
		*onto = *u.v
	}
}

// Set implements the flag.Value interface.
func (u *UintValue) Set(v string) error {
	if u.v == nil {
		u.v = new(uint)
	}
	parsed, err := strconv.ParseUint(v, 0, 64)
	*u.v = uint(parsed)
	return err
}

// String implements the flag.Value interface.
func (u *UintValue) String() string {
	var current uint
	if u.v != nil {
		current = *u.v
	}
	return fmt.Sprintf("%v", current)
}

// Float64ToUintValueFunc returns a mapstructure hook. The hook changes a
// float64 that goes into a UintValue to a UintValue.
func Float64ToUintValueFunc() mapstructure.DecodeHookFunc {
	return func(
		f reflect.Type,
		t reflect.Type,
		data interface{},
	) (interface{}, error) {
		if f.Kind() != reflect.Float64 {
			return data, nil
		}

		val := UintValue{}
		if t != reflect.TypeOf(val) {
			return data, nil
		}

		fv, ok := data.(float64)
		if !ok {
			return nil, fmt.Errorf("expected a float64, got %T", data)
		}
		if fv < 0 {
			return nil, fmt.Errorf("value cannot be negative")
		}

		// The Go specification gives a uint at least 32 bits. That size is
		// enough for the values of a configuration, so the hook does not
		// examine the uint size of the machine.
		if fv > (1<<32 - 1) {
			return nil, fmt.Errorf("value is too large")
		}

		val.v = new(uint)
		*val.v = uint(fv)
		return val, nil
	}
}

// VisitFn is the function that Visit calls for each file.
type VisitFn func(path string) error // semscope: allow(NASA-P10-09) the caller gives the action for each file.

// Visit calls the visitor function for path if path is a file. If path is a
// directory, Visit calls the visitor for each file in it, in alphabetical
// order. Visit does not go into the subdirectories.
func Visit(path string, visitor VisitFn) error {
	fi, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("error checking %q: %w", path, err)
	}

	if !fi.IsDir() {
		if err = visitor(path); err != nil {
			return fmt.Errorf("error in %q: %w", path, err)
		}
		return nil
	}

	contents, err := readDir(path)
	if err != nil {
		return err
	}

	sort.Sort(dirEnts(contents))
	for _, fi := range contents {
		if fi.IsDir() {
			continue
		}

		fullPath := filepath.Join(path, fi.Name())
		if err := visitor(fullPath); err != nil {
			return fmt.Errorf("error in %q: %w", fullPath, err)
		}
	}

	return nil
}

// readDir returns the entries of the directory path.
func readDir(path string) (contents []os.FileInfo, err error) {
	f, err := os.Open(path) //nolint:gosec // G304: the caller gives the directory.
	if err != nil {
		return nil, fmt.Errorf("error reading %q: %w", path, err)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("error closing %q: %w", path, closeErr)
		}
	}()

	contents, err = f.Readdir(-1)
	if err != nil {
		return nil, fmt.Errorf("error listing %q: %w", path, err)
	}
	return contents, nil
}

// dirEnts sorts directory entries by name with sort.Interface.
type dirEnts []os.FileInfo

func (d dirEnts) Len() int           { return len(d) }
func (d dirEnts) Less(i, j int) bool { return d[i].Name() < d[j].Name() }
func (d dirEnts) Swap(i, j int)      { d[i], d[j] = d[j], d[i] }
