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
	})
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
	})
	require.ErrorContains(t, err, "conflicting values")
	require.ErrorContains(t, err, "a.cue:1:")
	require.ErrorContains(t, err, "b.cue:1:")
}

func TestUnifyMap_Empty(t *testing.T) {
	got, err := UnifyMap("cfg", nil)
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestUnifyMap_Defaults(t *testing.T) {
	got, err := UnifyMap("cfg", []Text{
		{Name: "dev", Data: `log_level: *"DEBUG" | string
server: *true | bool
gossip_lan: probe_timeout: *"100ms" | string`},
		{Name: "a.cue", Data: `log_level: "trace"`},
	})
	require.NoError(t, err)
	require.Equal(t, map[string]interface{}{
		"log_level":  "trace",
		"server":     true,
		"gossip_lan": map[string]interface{}{"probe_timeout": "100ms"},
	}, got)
}
