// SPDX-License-Identifier: MPL-2.0

package cueconfig

import (
	"testing"

	"github.com/stretchr/testify/require"
)

type testMeta struct {
	Namespace *string `json:"namespace"`
}

type testItem struct {
	testMeta
	TestMeta2

	Port   *int           `json:"port"`
	TLS    *bool          `json:"tls_verify"`
	Config map[string]any `json:"config"`
	Token  *string        `json:"token_file"`
}

// TestMeta2 is an exported embedded struct.
type TestMeta2 struct {
	Partition *string `json:"partition"`
}

type testConfig struct {
	Name     *string             `json:"name"`
	Rate     *float64            `json:"rate"`
	Size     *uint64             `json:"size"`
	Tags     []string            `json:"tags"`
	Item     testItem            `json:"item"`
	Items    map[string]testItem `json:"items"`
	List     []testItem          `json:"list"`
	Internal string              `json:"-"`
}

func decodeText(t *testing.T, text string) (testConfig, error) {
	t.Helper()
	v, err := Unify("cfg", []Text{{Name: "a.cue", Data: text}}, nil)
	require.NoError(t, err)
	var out testConfig
	err = Decode("cfg", v, &out)
	return out, err
}

func TestDecode(t *testing.T) {
	got, err := decodeText(t, `
		name: *"web" | string
		rate: 5
		size: 7
		tags: ["a", "b"]
		item: {namespace: "ns1", partition: "p1", port: 80}
		items: "a.b": config: {whole: 1, part: 1.5, none: null, list: [1, {x: true}]}
		list: [{tls_verify: true}]
	`)
	require.NoError(t, err)
	require.Equal(t, "web", *got.Name)
	require.InDelta(t, 5.0, *got.Rate, 0)
	require.Equal(t, uint64(7), *got.Size)
	require.Equal(t, []string{"a", "b"}, got.Tags)
	require.Equal(t, "ns1", *got.Item.Namespace)
	require.Equal(t, "p1", *got.Item.Partition)
	require.Equal(t, 80, *got.Item.Port)
	require.Nil(t, got.Item.TLS)
	require.True(t, *got.List[0].TLS)
	require.Equal(t, map[string]any{
		"whole": int64(1), "part": 1.5, "none": nil, "list": []any{int64(1), map[string]any{"x": true}},
	}, got.Items["a.b"].Config)
}

func TestDecode_Errors(t *testing.T) {
	cases := map[string]struct {
		text string
		want []string
	}{
		"unknown keys": {
			"nam: 1\nitems: web: prt: 1\nlist: [{}, {foo: 1}]",
			[]string{"a.cue:1:1: invalid config key nam", "a.cue:2:13: invalid config key items[web].prt", "invalid config key list[1].foo"},
		},
		"case":           {`Name: "x"`, []string{"a.cue:1:1: invalid config key Name: use name"}},
		"underscore":     {`item: TLSVerify: true`, []string{"invalid config key item.TLSVerify: use item.tls_verify"}},
		"a secret":       {`items: web: token: "x"`, []string{"items[web].token: the value comes only from a file, use items[web].token_file"}},
		"agent field":    {`Internal: "x"`, []string{"invalid config key Internal"}},
		"null":           {`name: null`, []string{"the config key name is null"}},
		"null struct":    {`item: null`, []string{"the config key item is null"}},
		"string as int":  {`item: port: "80"`, []string{"item.port", "a.cue:1:"}},
		"part of an int": {`item: port: 1.5`, []string{"item.port"}},
		"negative uint":  {`size: -1`, []string{"a.cue:1:1: the config key size must be from 0"}},
		"int as struct":  {`item: 5`, []string{"item", "a.cue:1:"}},
		"int as map":     {`items: 5`, []string{"items"}},
		"string as list": {`tags: "a"`, []string{"tags"}},
		"not concrete":   {`name: string`, []string{"incomplete"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := decodeText(t, tc.text)
			for _, want := range tc.want {
				require.ErrorContains(t, err, want)
			}
		})
	}
}

// TestUnify_TagReference sets a tag of a field that another field refers to.
func TestUnify_TagReference(t *testing.T) {
	texts := []Text{{Name: "a.cue", Data: "dc: *\"dc1\" | string @tag(dc)\nname: \"web-\" + dc"}}
	got, err := UnifyMap("cfg", texts, []string{"dc=east"})
	require.NoError(t, err)
	require.Equal(t, map[string]interface{}{"dc": "east", "name": "web-east"}, got)
}
