// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package authmethod

import (
	"flag"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/api"
)

func TestNamespaceRuleFlags(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		args    []string
		set     bool
		want    []*api.ACLAuthMethodNamespaceRule
		wantErr string
	}{
		{name: "no flags", want: []*api.ACLAuthMethodNamespaceRule{}},
		{
			name: "two rules in order",
			args: []string{
				"-namespace-rule-selector", `value.team == "a"`, "-namespace-rule-bind-namespace", "team-a",
				"-namespace-rule-selector", "", "-namespace-rule-bind-namespace", "${value.ns}",
			},
			set: true,
			want: []*api.ACLAuthMethodNamespaceRule{
				{Selector: `value.team == "a"`, BindNamespace: "team-a"},
				{Selector: "", BindNamespace: "${value.ns}"},
			},
		},
		{
			name:    "selector without a bind namespace",
			args:    []string{"-namespace-rule-selector", "x"},
			set:     true,
			wantErr: "occurs 1 time(s) and the -namespace-rule-bind-namespace flag occurs 0 time(s)",
		},
		{
			name:    "empty bind namespace",
			args:    []string{"-namespace-rule-selector", "", "-namespace-rule-bind-namespace", ""},
			set:     true,
			wantErr: "a -namespace-rule-bind-namespace flag is empty",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var f NamespaceRuleFlags
			fs := flag.NewFlagSet("", flag.ContinueOnError)
			f.Init(fs)
			require.NoError(t, fs.Parse(tc.args))
			require.Equal(t, tc.set, f.IsSet())

			rules, err := f.Rules()
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, rules)
		})
	}
}
