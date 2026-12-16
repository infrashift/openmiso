// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"flag"
	"io"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/api"
)

// parseTemplated parses args with the flags for a token.
func parseTemplated(args ...string) (*TemplatedPolicyFlags, error) {
	f := &TemplatedPolicyFlags{}
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	f.AddFlags(fs, "token")
	f.AddAppendFlag(fs, "token")
	return f, fs.Parse(args)
}

func named(template, name string) *api.ACLTemplatedPolicy {
	return &api.ACLTemplatedPolicy{
		TemplateName: template, TemplateVariables: &api.ACLTemplatedPolicyVariables{Name: name},
	}
}

func TestTemplatedPolicyFlags(t *testing.T) {
	f, err := parseTemplated("-templated-policy", "builtin/service", "-var", "name:api",
		"-templated-policy", "builtin/dns", "-templated-policy", "builtin/node", "-var", "Name:n1")
	require.NoError(t, err)
	policies, err := f.Apply([]*api.ACLTemplatedPolicy{named("builtin/service", "old")})
	require.NoError(t, err)
	require.Equal(t, []*api.ACLTemplatedPolicy{
		named("builtin/service", "api"), {TemplateName: "builtin/dns"}, named("builtin/node", "n1"),
	}, policies)
	require.Equal(t, "builtin/service (Name: api)", TemplatedPolicyText(policies[0]))
	require.Equal(t, "builtin/dns", TemplatedPolicyText(policies[1]))

	f, err = parseTemplated("-append-templated-policy", "builtin/service", "-var", "name:api")
	require.NoError(t, err)
	policies, err = f.Apply([]*api.ACLTemplatedPolicy{named("builtin/service", "old")})
	require.NoError(t, err)
	require.Equal(t, []*api.ACLTemplatedPolicy{named("builtin/service", "old"), named("builtin/service", "api")}, policies)
}

func TestTemplatedPolicyFlags_Errors(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		err  string
	}{
		"variable first":   {[]string{"-var", "name:api"}, "must come before"},
		"no value":         {[]string{"-templated-policy", "x", "-var", "name"}, "malformed variable"},
		"empty value":      {[]string{"-templated-policy", "x", "-var", "name:"}, "malformed variable"},
		"unknown variable": {[]string{"-templated-policy", "x", "-var", "dc:a"}, "unknown variable"},
		"two values":       {[]string{"-templated-policy", "x", "-var", "name:a", "-var", "name:b"}, "two values"},
		"empty name":       {[]string{"-templated-policy", ""}, "is empty"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseTemplated(tc.args...)
			require.ErrorContains(t, err, tc.err)
		})
	}
	f, err := parseTemplated("-templated-policy", "x", "-append-templated-policy", "y")
	require.NoError(t, err)
	_, err = f.Apply(nil)
	require.ErrorContains(t, err, "Cannot combine")
}
