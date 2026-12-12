// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hcl2cue

import (
	"regexp"
	"testing"

	"github.com/shoenig/test/must"
)

func TestConvert(t *testing.T) {
	cases := map[string]struct {
		in   string
		want string
	}{
		"assignments": {
			in: `
node_name = "node-1"
server = true
bootstrap_expect = 3
ratio = 0.5
retry_join = ["a", "b"]
`,
			want: `node_name:        "node-1"
server:           true
bootstrap_expect: 3
ratio:            0.5
retry_join:       ["a", "b"]
`,
		},
		"block": {
			in: `ports { http = 8500 dns = -1 }`,
			want: `ports: {
	http: 8500
	dns:  -1
}
`,
		},
		"labeled blocks merge": {
			in: `
service "foo" { policy = "read" }
service "bar" { policy = "write" }
key_prefix "" { policy = "deny" }
`,
			want: `service: {
	foo: policy: "read"
	bar: policy: "write"
}
key_prefix: "": policy: "deny"
`,
		},
		"repeated blocks become a list": {
			in: `
service { name = "a" }
service { name = "b" }
`,
			want: `service: [
	{
		name: "a"
	},
	{
		name: "b"
	},
]
`,
		},
		"labels that need quotes": {
			in: `node_meta { "rack-id" = "r1" if = "x" _hidden = 1 }`,
			want: `node_meta: {
	"rack-id": "r1"
	"if":      "x"
	"_hidden": 1
}
`,
		},
		"strings": {
			in: `
bind_name = "svc-${value.name}"
text = "a \"quoted\" \\( word\n"
`,
			want: `bind_name: "svc-${value.name}"
text:      "a \"quoted\" \\( word\n"
`,
		},
		"heredoc": {
			in: "rules = <<EOT\nnode \"\" { policy = \"read\" }\nEOT\n",
			want: `rules: "node \"\" { policy = \"read\" }\n"
`,
		},
		"comments": {
			in: `
# the name
node_name = "n"
// the port
port = 1
`,
			want: `// the name
node_name: "n"
// the port
port: 1
`,
		},
		"a list and a block with one key become one list": {
			in: `
sources = [{ name = "a" }]
sources { name = "b" }
`,
			want: `sources: [
	{
		name: "a"
	},
	{
		name: "b"
	},
]
`,
		},
		"list of objects": {
			in: `checks = [{ id = "a" }, { id = "b" }]`,
			want: `checks: [{
	id: "a"
}, {
	id: "b"
}]
`,
		},
		"empty": {
			in:   ``,
			want: ``,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Convert(c.in)
			must.NoError(t, err)
			must.Eq(t, c.want, got)
		})
	}
}

func TestConvert_Errors(t *testing.T) {
	cases := map[string]struct {
		in      string
		wantErr string
	}{
		"bad hcl":            {in: `a = [`, wantErr: "parse the HCL"},
		"value and children": {in: "a = 1\na \"x\" { b = 2 }\n", wantErr: `the key "a" has a value and labeled blocks`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Convert(c.in)
			must.ErrorContains(t, err, c.wantErr)
		})
	}
}

func TestRewrite(t *testing.T) {
	src := "package p\n\nfunc f() {\n\ta := ACLPolicy{Rules: `node \"\" { policy = \"read\" }`}\n" +
		"\tb := ACLPolicy{Rules: fmt.Sprintf(`service %q { policy = \"%s\" }\nport = %d`, n, p, 1)}\n" +
		"\tc := ACLPolicy{Rules: `{\"node\": {}}`}\n" +
		"\td := NewTestAgent(t, `\n\t\tnode_name = \"x\"\n\t`)\n}\n"
	res, err := Rewrite("p.go", []byte(src), Site{Fields: []string{"Rules"}, Calls: []string{"NewTestAgent"}, ArgIndex: 1})
	must.NoError(t, err)
	must.SliceEmpty(t, res.Problems)
	must.Eq(t, 3, res.Changed)
	want := "package p\n\nfunc f() {\n\ta := ACLPolicy{Rules: `node: \"\": policy: \"read\"`}\n" +
		"\tb := ACLPolicy{Rules: fmt.Sprintf(`\n\t\tservice: %q: policy: \"%s\"\n\t\tport: %d\n\t`, n, p, 1)}\n" +
		"\tc := ACLPolicy{Rules: `{\"node\": {}}`}\n" +
		"\td := NewTestAgent(t, `\n\t\tnode_name: \"x\"\n\t`)\n}\n"
	must.Eq(t, want, string(res.Source))
}

func TestRewrite_Match(t *testing.T) {
	src := "package p\n\nfunc f() {\n" +
		"\ta := tokenWithRules(t, `service \"web\" { policy = \"read\" }`)\n" +
		"\tb := helper(fmt.Sprintf(`node %q { policy = \"write\" }`, n))\n" +
		"\tc := agentConfig(`acl { default_policy = \"deny\" }`)\n}\n"
	res, err := Rewrite("p.go", []byte(src), Site{Match: regexp.MustCompile(`\bpolicy *= *"`)})
	must.NoError(t, err)
	must.SliceEmpty(t, res.Problems)
	must.Eq(t, 2, res.Changed)
	want := "package p\n\nfunc f() {\n" +
		"\ta := tokenWithRules(t, `service: web: policy: \"read\"`)\n" +
		"\tb := helper(fmt.Sprintf(`node: %q: policy: \"write\"`, n))\n" +
		"\tc := agentConfig(`acl { default_policy = \"deny\" }`)\n}\n"
	must.Eq(t, want, string(res.Source))
}

func TestRewrite_Skip(t *testing.T) {
	src := "package p\n\nvar a = f(`service \"web\" { policy = \"read\" }`)\n" +
		"var b = f(`kind = \"service-resolver\"\nload_balancer { policy = \"ring_hash\" }`)\n"
	res, err := Rewrite("p.go", []byte(src), Site{
		Match: regexp.MustCompile(`\bpolicy *= *"`),
		Skip:  regexp.MustCompile(`(?i)\bkind *=`),
	})
	must.NoError(t, err)
	must.Eq(t, 1, res.Changed)
	must.StrContains(t, string(res.Source), "load_balancer { policy = \"ring_hash\" }")
}

func TestRewriteText(t *testing.T) {
	src := "upsert_config_entry primary '\nkind = \"service-defaults\"\nname = \"s1\"\n'\n" +
		"upsert_config_entry primary 'kind = \"mesh\"'\n"
	res := RewriteText([]byte(src), regexp.MustCompile(`(?s)upsert_config_entry +\S+ +'([^']*)'`))
	must.SliceEmpty(t, res.Problems)
	must.Eq(t, 2, res.Changed)
	want := "upsert_config_entry primary '\nkind: \"service-defaults\"\nname: \"s1\"\n'\n" +
		"upsert_config_entry primary 'kind: \"mesh\"'\n"
	must.Eq(t, want, string(res.Source))
}
