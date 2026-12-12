// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package cueconfig

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeMap(t *testing.T) {
	got, err := DecodeMap("test", `
		Kind: "proxy-defaults"
		Name: "global"
		Config: {
			int:   19
			float: 1.5
			bool:  true
			null:  null
			list: [1, "a", {b: 2}]
		}
		MeshGateway: Mode: "local"
	`)
	require.NoError(t, err)
	require.Equal(t, map[string]interface{}{
		"Kind": "proxy-defaults",
		"Name": "global",
		"Config": map[string]interface{}{
			"int":   19,
			"float": 1.5,
			"bool":  true,
			"null":  nil,
			"list":  []interface{}{1, "a", map[string]interface{}{"b": 2}},
		},
		"MeshGateway": map[string]interface{}{"Mode": "local"},
	}, got)
}

func TestDecodeMap_JSON(t *testing.T) {
	got, err := DecodeMap("test", `{"kind": "service-defaults", "name": "web", "list": []}`)
	require.NoError(t, err)
	require.Equal(t, map[string]interface{}{
		"kind": "service-defaults", "name": "web", "list": []interface{}{},
	}, got)
}

func TestDecodeMap_Errors(t *testing.T) {
	cases := map[string]struct {
		src     string
		wantErr string
	}{
		"syntax":       {src: `a: `, wantErr: "test:1:4"},
		"conflict":     {src: "a: 1\na: 2", wantErr: "conflicting values"},
		"not concrete": {src: `a: int`, wantErr: "incomplete"},
		"not a struct": {src: `[1, 2]`, wantErr: "the top level must be a struct"},
		"hcl":          {src: `Kind = "proxy-defaults"`, wantErr: "the text must be CUE or JSON"},
		"too deep":     {src: "a: " + strings.Repeat("[", maxDepth+2) + strings.Repeat("]", maxDepth+2), wantErr: "levels deep"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := DecodeMap("test", c.src)
			require.ErrorContains(t, err, c.wantErr)
		})
	}
}

func TestUnifyMap(t *testing.T) {
	got, err := UnifyMap("cfg", []Text{
		{Name: "a.cue", Data: `datacenter: "dc1"
services: web: port: 80`},
		{Name: "b.json", Data: `{"datacenter": "dc1", "services": {"db": {"port": 5432}}}`},
	}, nil)
	require.NoError(t, err)
	require.Equal(t, map[string]interface{}{
		"datacenter": "dc1",
		"services": map[string]interface{}{
			"web": map[string]interface{}{"port": 80},
			"db":  map[string]interface{}{"port": 5432},
		},
	}, got)
}

func TestUnifyMap_Conflict(t *testing.T) {
	_, err := UnifyMap("cfg", []Text{
		{Name: "a.cue", Data: `datacenter: "dc1"`},
		{Name: "b.cue", Data: `datacenter: "dc2"`},
	}, nil)
	require.ErrorContains(t, err, "conflicting values")
	require.ErrorContains(t, err, "a.cue:1:")
	require.ErrorContains(t, err, "b.cue:1:")
}

func TestUnifyMap_Empty(t *testing.T) {
	got, err := UnifyMap("cfg", nil, nil)
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestUnifyMap_Defaults(t *testing.T) {
	got, err := UnifyMap("cfg", []Text{
		{Name: "dev", Data: `log_level: *"DEBUG" | string
server: *true | bool
gossip_lan: probe_timeout: *"100ms" | string`},
		{Name: "a.cue", Data: `log_level: "trace"`},
	}, nil)
	require.NoError(t, err)
	require.Equal(t, map[string]interface{}{
		"log_level":  "trace",
		"server":     true,
		"gossip_lan": map[string]interface{}{"probe_timeout": "100ms"},
	}, got)
}

func TestUnify_Tags(t *testing.T) {
	texts := []Text{
		{Name: "a.cue", Data: `datacenter: string @tag(dc)
ports: http: *8500 | int @tag(http, type=int)
server: bool @tag(server,type=bool)`},
	}
	got, err := UnifyMap("cfg", texts, []string{"dc=east", "server=true"})
	require.NoError(t, err)
	require.Equal(t, map[string]interface{}{
		"datacenter": "east",
		"ports":      map[string]interface{}{"http": 8500},
		"server":     true,
	}, got)

	got, err = UnifyMap("cfg", texts, []string{"dc=east", "server=false", "http=9500"})
	require.NoError(t, err)
	ports, ok := got["ports"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, 9500, ports["http"])
}

func TestUnify_TagErrors(t *testing.T) {
	texts := []Text{{Name: "a.cue", Data: `datacenter: "dc1" @tag(dc)
port: int @tag(port,type=int)`}}
	cases := map[string]struct {
		tags []string
		want string
	}{
		"undeclared": {[]string{"region=x"}, `the tag "region" is not declared`},
		"no value":   {[]string{"dc"}, "must have the form key=value"},
		"two times":  {[]string{"dc=a", "dc=b"}, "comes two times"},
		"not an int": {[]string{"port=x"}, `must be an int`},
		"conflict":   {[]string{"dc=east", "port=1"}, "conflicting values"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := UnifyMap("cfg", texts, tc.tags)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestUnifyText(t *testing.T) {
	got, err := UnifyText("cfg", []Text{
		{Name: "dev", Data: `log_level: *"DEBUG" | string`},
		{Name: "a.cue", Data: `datacenter: "dc1" @tag(dc)`},
	}, []string{"dc=dc1"})
	require.NoError(t, err)
	require.Equal(t, "datacenter: \"dc1\" @tag(dc)\nlog_level:  \"DEBUG\"\n", got)
}
