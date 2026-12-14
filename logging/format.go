// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"bytes"
	"encoding"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
)

// The time formats of the log lines. They are the formats of go-hclog.
const (
	timeFormatText = "2006-01-02T15:04:05.000Z0700"
	timeFormatJSON = "2006-01-02T15:04:05.000000Z07:00"
)

// missingKey is the key of a value that has no key.
const missingKey = "EXTRA_VALUE_AT_END"

// levelBracket returns the level tag of a text line, for example "[INFO] ".
// Each tag has seven characters.
func levelBracket(l slog.Level) string {
	switch {
	case l < slog.LevelDebug:
		return "[TRACE]"
	case l < slog.LevelInfo:
		return "[DEBUG]"
	case l < slog.LevelWarn:
		return "[INFO] "
	case l < slog.LevelError:
		return "[WARN] "
	default:
		return "[ERROR]"
	}
}

// levelName returns the level name of a JSON line, for example "info".
func levelName(l slog.Level) string {
	return strings.ToLower(strings.TrimSpace(strings.Trim(levelBracket(l), "[] ")))
}

// Format returns e as one line in the text format or the JSON format of
// go-hclog. Each call returns a new slice.
func Format(e *Entry, asJSON bool) []byte {
	return format(e, asJSON, timeFormatText)
}

// format returns e as one line. timeFormat is the time format of the text
// format.
func format(e *Entry, asJSON bool, timeFormat string) []byte {
	if asJSON {
		return formatJSON(e)
	}
	return formatText(e, timeFormat)
}

// formatText returns e in the text format of go-hclog:
//
//	2006-01-02T15:04:05.000Z0700 [INFO]  name: message: key=value
func formatText(e *Entry, timeFormat string) []byte {
	var b bytes.Buffer
	b.WriteString(e.Time.Format(timeFormat))
	b.WriteByte(' ')
	b.WriteString(levelBracket(e.Level))
	b.WriteByte(' ')
	switch {
	case e.Name != "" && e.Message != "":
		b.WriteString(e.Name)
		b.WriteString(": ")
		b.WriteString(e.Message)
	case e.Name != "":
		b.WriteString(e.Name)
	default:
		b.WriteString(e.Message)
	}

	if len(e.Attrs) > 0 {
		b.WriteByte(':')
		for _, fa := range flattenAttrs(e.Attrs) {
			writeTextAttr(&b, fa.key, fa.value)
		}
	}
	b.WriteByte('\n')
	return b.Bytes()
}

// writeTextAttr writes one attribute as " key=value".
func writeTextAttr(b *bytes.Buffer, key string, v slog.Value) {
	val, raw := textValue(v)
	switch {
	case val == "":
		b.WriteByte(' ')
		b.WriteString(key)
		b.WriteString(`=""`)
	case strings.Contains(val, "\n"):
		// A value with more than one line goes below the message, and each of
		// its lines starts with "  | ".
		b.WriteString("\n  ")
		b.WriteString(key)
		b.WriteString("=\n")
		for line := range strings.SplitSeq(strings.TrimRight(val, "\n"), "\n") {
			b.WriteString("  | ")
			b.WriteString(line)
			b.WriteByte('\n')
		}
		b.WriteString("  ")
	case !raw && needsQuoting(val):
		b.WriteByte(' ')
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(strconv.Quote(val))
	default:
		b.WriteByte(' ')
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(val)
	}
}

// textValue returns the text of a value. An error gives its Error text. A
// slice gives its items in brackets. raw is true for a slice: its text does
// not go in quotes.
func textValue(v slog.Value) (val string, raw bool) {
	switch v.Kind() {
	case slog.KindString:
		return v.String(), false
	case slog.KindInt64:
		return strconv.FormatInt(v.Int64(), 10), false
	case slog.KindUint64:
		return strconv.FormatUint(v.Uint64(), 10), false
	case slog.KindAny:
		a := v.Any()
		if err, ok := a.(error); ok {
			return err.Error(), false
		}
		if rv := reflect.ValueOf(a); rv.Kind() == reflect.Slice {
			return renderSlice(rv), true
		}
		return fmt.Sprint(a), false
	default:
		return v.String(), false
	}
}

// renderSlice returns the items of a slice in brackets, as go-hclog writes
// them: ["a", "b"] or [1, 2].
func renderSlice(v reflect.Value) string {
	var b strings.Builder
	b.WriteByte('[')
	for i := range v.Len() {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(sliceItem(v.Index(i)))
	}
	b.WriteByte(']')
	return b.String()
}

// sliceItem returns the text of one item of a slice. A string goes in
// quotes. Other text goes in quotes if it has a space.
func sliceItem(sv reflect.Value) string {
	switch sv.Kind() {
	case reflect.String:
		return strconv.Quote(sv.String())
	case reflect.Int, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(sv.Int(), 10)
	case reflect.Uint, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(sv.Uint(), 10)
	default:
		val := fmt.Sprintf("%v", sv.Interface())
		if strings.ContainsAny(val, " \t\n\r") {
			val = strconv.Quote(val)
		}
		return val
	}
}

// needsQuoting returns true if val has a character outside the range from
// '-' to '~'. go-hclog puts such a value in quotes.
func needsQuoting(val string) bool {
	for _, r := range val {
		if r < '-' || r > '~' {
			return true
		}
	}
	return false
}

// formatJSON returns e as one JSON object, with the keys of go-hclog:
// "@timestamp", "@level", "@message" and "@module".
func formatJSON(e *Entry) []byte {
	m := make(map[string]any, len(e.Attrs)+4)
	for _, fa := range flattenAttrs(e.Attrs) {
		m[fa.key] = jsonValue(fa.value)
	}
	m["@timestamp"] = e.Time.Format(timeFormatJSON)
	m["@level"] = levelName(e.Level)
	m["@message"] = e.Message
	if e.Name != "" {
		m["@module"] = e.Name
	}

	line, err := json.Marshal(m)
	if err != nil {
		// A value that JSON cannot encode gives its text.
		for k, v := range m {
			m[k] = fmt.Sprint(v)
		}
		line, err = json.Marshal(m)
	}
	if err != nil {
		line = []byte(`{"@level":"error","@message":"the log entry cannot be encoded as JSON"}`)
	}
	return append(line, '\n')
}

// jsonAny returns the JSON value of a. An error that has no JSON or text
// encoding gives its Error text, as in go-hclog.
func jsonAny(a any) any {
	err, ok := a.(error)
	if !ok {
		return a
	}
	switch err.(type) { //nolint:errorlint // json.Marshal encodes the outer value, so only its type is important.
	case json.Marshaler, encoding.TextMarshaler:
		return err
	default:
		return err.Error()
	}
}

// jsonValue returns the JSON value of v.
func jsonValue(v slog.Value) any {
	if v.Kind() == slog.KindAny {
		return jsonAny(v.Any())
	}
	return v.Any()
}

// maxGroupDepth is the maximum depth of the attribute groups. A deeper group
// gives its text, as one value.
const maxGroupDepth = 16

// flatAttr is one attribute with the full key, for example "req.peer.addr".
type flatAttr struct {
	key   string
	value slog.Value
}

// attrFrame is the state of one group in flattenAttrs.
type attrFrame struct {
	prefix string
	attrs  []slog.Attr
	next   int
}

// flattenAttrs returns the attributes in their order. The key of an
// attribute in a group starts with the group key: the group "req" with the
// key "name" gives "req.name". A group with no key adds its attributes with no prefix. An
// empty attribute and an empty group give nothing, as slog requires.
func flattenAttrs(attrs []slog.Attr) []flatAttr {
	out := make([]flatAttr, 0, len(attrs))
	stack := make([]attrFrame, 1, maxGroupDepth)
	stack[0] = attrFrame{attrs: attrs}
	// Each step takes one attribute or removes one frame.
	// semscope: allow(NASA-P10-02) each step takes one attribute or removes one frame, so the loop ends after all the attributes
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.next == len(top.attrs) {
			stack = stack[:len(stack)-1]
			continue
		}
		a := top.attrs[top.next]
		top.next++
		v := a.Value.Resolve()
		switch {
		case a.Equal(slog.Attr{}):
		case v.Kind() != slog.KindGroup:
			out = append(out, flatAttr{key: top.prefix + a.Key, value: v})
		case len(stack) == maxGroupDepth:
			out = append(out, flatAttr{key: top.prefix + a.Key, value: slog.StringValue(v.String())})
		case a.Key == "":
			stack = append(stack, attrFrame{prefix: top.prefix, attrs: v.Group()})
		default:
			stack = append(stack, attrFrame{prefix: top.prefix + a.Key + ".", attrs: v.Group()})
		}
	}
	return out
}
