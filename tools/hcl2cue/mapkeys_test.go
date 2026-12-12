// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hcl2cue

import (
	"strings"
	"testing"
)

func TestMapKeys(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{
			name: "list of services",
			src: `services: [{
	name: "web"
	port: 80
}, {
	id:   "s2-v1"
	name: "s2"
	checks: [{name: "c"}]
}]`,
			want: `services: {
	web: {
		port: 80
	}
	"s2-v1": {
		name:   "s2"
		checks: [{name: "c"}]
	}
}`,
		},
		{
			name: "single check",
			src: `check: {
	id:  "mem"
	ttl: "10s"
}`,
			want: `checks: mem: {
	ttl: "10s"
}`,
		},
		{
			name: "map form stays",
			src:  `services: web: port: 80`,
			want: `services: web: port: 80`,
		},
		{
			name: "config entry stays",
			src: `kind: "terminating-gateway"
services: [{name: "web"}]`,
			want: `kind: "terminating-gateway"
services: [{name: "web"}]`,
		},
		{
			name: "kind in a service",
			src: `service: {
	kind: "connect-proxy"
	name: "web-proxy"
}`,
			want: `services: "web-proxy": {
	kind: "connect-proxy"
}`,
		},
		{
			name: "other keys stay",
			src:  `datacenter: "dc1"`,
			want: `datacenter: "dc1"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := MapKeys(tc.src)
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(got) != tc.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

func TestMapKeys_NoKey(t *testing.T) {
	_, err := MapKeys(`services: [{port: 80}]`)
	if err == nil || !strings.Contains(err.Error(), "no id and no name") {
		t.Fatalf("got error %v", err)
	}
}
