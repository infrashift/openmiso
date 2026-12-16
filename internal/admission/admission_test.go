// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// maxCheckTime is much more than a check needs, also on a loaded host with the
// race detector. A constraint that CUE cannot complete needs minutes.
const maxCheckTime = 30 * time.Second

func TestConstraint_Check(t *testing.T) {
	t.Parallel()
	byKey := "// The ports are numbers.\nif key =~ \"/port$\" {value: =~\"^[0-9]+$\"}\nif key =~ \"/name$\" && flags == 0 {value: !=key}"
	for name, tc := range map[string]struct {
		constraint string
		write      Write
		want       string // The field of the error, or empty.
	}{
		"suffix":            {`value: =~"dc1$"`, Write{Value: "a.dc1"}, ""},
		"another suffix":    {`value: =~"dc1$"`, Write{Value: "secret.dc2"}, "value"},
		"alternative":       {`value: "dev" | "test" | "prod"`, Write{Value: "test"}, ""},
		"no alternative":    {`value: "dev" | "test" | "prod"`, Write{Value: "secret"}, "value"},
		"and":               {`value: string & !="" & !~"secret"`, Write{Value: "secret"}, "value"},
		"if port":           {byKey, Write{Key: "a/port", Value: "80"}, ""},
		"if port, text":     {byKey, Write{Key: "a/port", Value: "secret"}, "value"},
		"if name":           {byKey, Write{Key: "a/name", Value: "a/name"}, "value"},
		"if name, flags":    {byKey, Write{Key: "a/name", Value: "a/name", Flags: 1}, ""},
		"no condition":      {byKey, Write{Key: "a/other", Value: "x"}, ""},
		"declared field":    {"key: string\n" + byKey, Write{Key: "a/port", Value: "secret"}, "value"},
		"flags":             {`flags: >=1 & <=8`, Write{Flags: 9}, "flags"},
		"large flags":       {`flags: >=1`, Write{Flags: 1<<64 - 1}, ""},
		"key":               {`key: =~"^[a-z/]+$"`, Write{Key: "A"}, "key"},
		"not UTF-8":         {`value: string`, Write{Value: "\xff"}, "UTF-8"},
		"CUE in a value":    {`value: =~"dc1$"`, Write{Value: "\"\nvalue: string // \\(key) dc1"}, ""},
		"line end in value": {`value: =~"^[0-9]+$"`, Write{Value: "80\nsecret"}, "value"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, err := Compile(tc.constraint)
			require.NoError(t, err)
			err = c.Check(&tc.write)
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.want)
			require.NotContains(t, err.Error(), "secret", "the error has the value")
		})
	}
}

func TestCompile_Refuses(t *testing.T) {
	t.Parallel()
	for name, constraint := range map[string]string{
		"empty":                " \n",
		"too long":             `value: "` + strings.Repeat("a", maxConstraintBytes) + `"`,
		"not CUE":              `value: =~`,
		"bad regexp":           `value: =~"("`,
		"regexp of writer":     `value: =~key`,
		"regexp of writer, if": `if value =~ key {value: "a"}`,
		"large regexps":        `value: =~"^((a{30}){30}b?)*$" & =~"^((a{30}){30}c?)*$"`,
		"many alternatives":    `value: "a"` + strings.Repeat(`|"b"`, maxAlternatives),
		"float":                `flags: <1e999999999`,
		"null":                 `value: "a" | null`,
		"misspelled field":     `valeu: =~"a"`,
		"optional field":       `value?: =~"a"`,
		"required field":       `value!: =~"a"`,
		"text label":           `"value": "a"`,
		"pattern label":        `[string]: "a"`,
		"unknown name":         `value: vale`,
		"predeclared":          `value: __string`,
		"package":              "package x\nvalue: string",
		"import":               "import \"strings\"\nvalue: strings.MinRunes(1)",
		"function":             `flags: len(value)`,
		"loop":                 `for x in [1, 2] {value: "a"}`,
		"loop in a condition":  `if key == "a" for x in [1] {value: "a"}`,
		"let":                  "let x = 5\nvalue: string",
		"struct":               `value: {a: 1}`,
		"list":                 `value: [1]`,
		"embedded":             `"a"`,
		"ellipsis":             `...`,
		"interpolation":        `value: "\(key)"`,
		"arithmetic":           `value: "a" * 100000000`,
		"addition":             `value: key + key`,
		"default":              `value: *"a" | "b"`,
		"alternative of bound": `value: =~"a" | =~"b"`,
		"alternative in right": `value: "a" | ("b" | =~"c")`,
		"alternative of names": `value: key | "a"`,
		"attribute":            `value: string @tag(x)`,
		"file attribute":       "@if(x)\nvalue: string",
		"never true":           `value: 5`,
		"never true, two":      `value: "a" & "b"`,
		"deep":                 "value: " + strings.Repeat("(", 40) + `"a"` + strings.Repeat(")", 40),
		"deep conditions":      strings.Repeat(`if flags == 0 {`, 40) + `value: "a"` + strings.Repeat("}", 40),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := Compile(constraint)
			require.Error(t, err)
		})
	}
}

// TestConstraint_Time checks that the largest constraints and values that
// Compile accepts take a short time.
func TestConstraint_Time(t *testing.T) {
	t.Parallel()
	large := strings.Repeat("a", 512*1024)
	repeat := func(limit int, format, separator string) string {
		parts := make([]string, 0, maxConstraintBytes)
		size := len("value: ")
		for i := range limit {
			part := strings.ReplaceAll(format, "N", fmt.Sprint(i))
			size += len(part) + len(separator)
			if size > maxConstraintBytes {
				break
			}
			parts = append(parts, part)
		}
		return strings.Join(parts, separator)
	}
	for name, constraint := range map[string]string{
		"alternatives":            "value: " + repeat(maxAlternatives, `"N"`, "|"),
		"groups of alternatives":  "value: " + repeat(maxAlternatives/3, `("a"|"b"|"N")`, "&"),
		"alternatives in fields":  repeat(maxAlternatives/3, `value: "a"|"b"|"N"`, "\n"),
		"bounds":                  "value: " + repeat(120, `!~"bN"`, "&"),
		"bounds in fields":        repeat(80, `value: !~"^(a|b)*N$"`, "\n"),
		"conditions":              repeat(120, `if value != "N" {value: !~"N$"}`, "\n"),
		"conditions of all types": repeat(maxAlternatives/3, `if value != "N" && (key != "N" || flags == N) {value: !="N", key: "a"|"b"|"N"}`, "\n"),
		"large regexp":            `value: =~"^((a{30}){30}b?)*$"`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			c, err := Compile(constraint)
			require.NoError(t, err)
			compiled := time.Since(start)
			for _, value := range []string{"a", large} {
				start = time.Now()
				result := c.Check(&Write{Key: "a", Value: value})
				elapsed := time.Since(start)
				t.Logf("compile %s, check %s, %v", compiled, elapsed, result)
				require.Less(t, elapsed, maxCheckTime)
			}
		})
	}
}

func TestConstraint_Concurrent(t *testing.T) {
	t.Parallel()
	c, err := Compile(`value: =~"^[0-9]+$"`)
	require.NoError(t, err)
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			for i := range 100 {
				number := c.Check(&Write{Value: fmt.Sprint(i)})
				text := c.Check(&Write{Value: "text"})
				if number != nil || text == nil {
					t.Errorf("incorrect result: %v, %v", number, text)
				}
			}
		})
	}
	group.Wait()
}

// FuzzCompile checks that a text that Compile accepts stops in a short time and
// does not cause a panic.
func FuzzCompile(f *testing.F) {
	f.Add(`value: "a" | "b"`, "a")
	f.Add(`if key =~ "x" && flags > 2 {value: !=key & string}`, "b")
	f.Add("value: =~\"^a\"\nflags: <5", "\xff")
	f.Fuzz(func(t *testing.T, text, value string) {
		c, err := Compile(text)
		if err != nil {
			return
		}
		start := time.Now()
		_ = c.Check(&Write{Key: "k", Value: value}) //nolint:errcheck // only the time and a panic are important. semscope: allow(NASA-P10-07) the same reason.
		if elapsed := time.Since(start); elapsed > maxCheckTime {
			t.Fatalf("the check of %q took %s", text, elapsed)
		}
	})
}
