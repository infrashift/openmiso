// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/internal/admission"
)

func admissionAuthorizer(t *testing.T, conf *Config, rules ...string) Authorizer {
	t.Helper()
	policies := make([]*Policy, 0, len(rules))
	for _, r := range rules {
		p, err := NewPolicyFromSource(r, conf, nil)
		require.NoError(t, err)
		policies = append(policies, p)
	}
	authz, err := NewPolicyAuthorizerWithDefaults(DenyAll(), policies, conf)
	require.NoError(t, err)
	return authz
}

func kvWrite(key, value string) *KVWrite {
	return &KVWrite{Write: admission.Write{Key: key, Value: value}}
}

func TestAdmission_KeyWrite(t *testing.T) {
	t.Parallel()
	const digits = `key_prefix: "app/": {policy: "write", admission: {constraint: "value: =~\"^[0-9]+$\""}}`
	for name, tc := range map[string]struct {
		rules    []string
		ctx      AuthorizerContext
		key      string
		value    string
		want     EnforcementDecision
		warnings int
	}{
		"agrees":       {rules: []string{digits}, key: "app/a", value: "1", want: Allow},
		"not a number": {rules: []string{digits}, key: "app/a", value: "x", want: Deny},
		"an exact rule has priority": {
			rules: []string{digits, `key: "app/a": policy: "write"`}, key: "app/a", value: "x", want: Allow,
		},
		"two policies": {
			rules: []string{digits, `key_prefix: "app/": policy: "write"`}, key: "app/a", value: "x", want: Deny,
		},
		"two policies, other order": {
			rules: []string{`key_prefix: "app/": policy: "write"`, digits}, key: "app/a", value: "x", want: Deny,
		},
		"two constraints": {
			rules: []string{digits, `key_prefix: "app/": {policy: "write", admission: constraint: "value: !=\"1\""}`},
			key:   "app/a", value: "1", want: Deny,
		},
		"a read rule and a write rule": {
			rules: []string{`key_prefix: "app/": policy: "read"`, digits}, key: "app/a", value: "x", want: Deny,
		},
		"a deny rule": {
			rules: []string{digits, `key_prefix: "app/": policy: "deny"`}, key: "app/a", value: "1", want: Deny,
		},
		"advisory": {
			rules: []string{`key: a: {policy: "write", admission: {constraint: "value: \"b\"", enforcement: "advisory"}}`},
			key:   "a", value: "x", want: Allow, warnings: 1,
		},
		"namespace block": {
			rules: []string{`namespace: team: {` + digits + `}`}, ctx: AuthorizerContext{Namespace: "team"},
			key: "app/a", value: "x", want: Deny,
		},
		"partition block": {
			rules: []string{`partition: p1: {namespace_prefix: "": {` + digits + `}}`},
			ctx:   AuthorizerContext{Partition: "p1", Namespace: "team"}, key: "app/a", value: "x", want: Deny,
		},
		"partition block, agrees": {
			rules: []string{`partition: p1: {` + digits + `}`}, ctx: AuthorizerContext{Partition: "p1"},
			key: "app/a", value: "1", want: Allow,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checker := admissionAuthorizer(t, nil, tc.rules...)
			ctx := tc.ctx
			ctx.KV = kvWrite(tc.key, tc.value)
			require.Equal(t, tc.want, checker.KeyWrite(tc.key, &ctx))
			require.Len(t, ctx.KV.Warnings, tc.warnings)
		})
	}
	checker := admissionAuthorizer(t, nil, digits)
	require.Equal(t, Allow, checker.KeyWrite("app/a", nil), "a question without a value")
	require.Equal(t, Allow, checker.KeyWrite("app/a", &AuthorizerContext{}), "a question without a value")
}

// TestAdmission_MergeKeepsRules checks that a merge does not change the rules of
// a policy, because the tokens share the policies.
func TestAdmission_MergeKeepsRules(t *testing.T) {
	t.Parallel()
	first, err := NewPolicyFromSource(`key: a: {policy: "write", admission: constraint: "value: \"a\""}`, nil, nil)
	require.NoError(t, err)
	second, err := NewPolicyFromSource(`key: a: {policy: "write", admission: constraint: "value: \"b\""}`, nil, nil)
	require.NoError(t, err)
	for range 2 {
		merged := MergePolicies([]*Policy{first, second})
		require.Len(t, merged.Keys, 1)
		require.Len(t, merged.Keys[0].Admissions, 2)
	}
	require.Len(t, first.Keys[0].Admissions, 1)
	require.Len(t, second.Keys[0].Admissions, 1)
}

// TestAdmission_NotCompiled checks that a policy that nothing compiled refuses.
func TestAdmission_NotCompiled(t *testing.T) {
	t.Parallel()
	write := kvWrite("a", "a")
	require.False(t, (&Admission{Constraint: `value: "a"`}).admit(write))
	require.Error(t, write.Refused)
}

func TestAdmission_IncorrectRules(t *testing.T) {
	t.Parallel()
	for rules, want := range map[string]string{
		`key: a: {policy: "read", admission: constraint: "value: \"a\""}`:                       "only for a key rule with write",
		`key: a: {policy: "write", admission: {constraint: "value: \"a\"", enforcement: "no"}}`: "enforcement",
		`key: a: {policy: "write", admission: {enforcement: "advisory"}}`:                       "constraint",
		`key: a: {policy: "write", admission: constraint: ""}`:                                  "empty",
		`key: a: {policy: "write", admission: constraint: "valeu: \"a\""}`:                      "only the fields",
		`key: a: {policy: "write", admission: {constraint: "value: \"a\"", level: "x"}}`:        "level",
		`service: a: {policy: "write", admission: constraint: "value: \"a\""}`:                  "admission",
		`namespace: n: key_prefix: a: {policy: "write", admission: constraint: "value: 5"}`:     "no write can agree",
	} {
		_, err := NewPolicyFromSource(rules, nil, nil)
		require.ErrorContains(t, err, want, rules)
	}
}
