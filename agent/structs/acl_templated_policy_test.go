// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
)

func templatedPolicy(template, name string) *ACLTemplatedPolicy {
	p := &ACLTemplatedPolicy{TemplateName: template}
	if name != "" {
		p.TemplateVariables = &ACLTemplatedPolicyVariables{Name: name}
	}
	return p
}

// TestACLTemplates checks that each template makes rules that parse.
func TestACLTemplates(t *testing.T) {
	for _, template := range ACLTemplates() {
		t.Run(template.TemplateName, func(t *testing.T) {
			name := ""
			if template.Schema != "" {
				name = "api"
				require.ErrorContains(t, templatedPolicy(template.TemplateName, "").Check(nil), "needs the variable Name")
			} else {
				require.ErrorContains(t, templatedPolicy(template.TemplateName, "api").Check(nil), "has no variables")
			}
			p := templatedPolicy(template.TemplateName, name)
			require.NoError(t, p.Check(nil))
			policy, err := p.SyntheticPolicy(nil)
			require.NoError(t, err)
			require.NotContains(t, policy.Rules, "{{")
			require.Len(t, policy.ID, 64)
		})
	}
}

// TestACLTemplatedPolicy_Authorizer checks the access of a service template.
func TestACLTemplatedPolicy_Authorizer(t *testing.T) {
	policy, err := templatedPolicy(ACLTemplateService, "api").SyntheticPolicy(nil)
	require.NoError(t, err)
	parsed, err := acl.NewPolicyFromSource(policy.Rules, nil, nil)
	require.NoError(t, err)
	authz, err := acl.NewPolicyAuthorizerWithDefaults(acl.DenyAll(), []*acl.Policy{parsed}, nil)
	require.NoError(t, err)

	require.Equal(t, acl.Allow, authz.ServiceWrite("api", nil))
	require.Equal(t, acl.Allow, authz.ServiceWrite("api-sidecar-proxy", nil))
	require.Equal(t, acl.Deny, authz.ServiceWrite("api2", nil))
	require.Equal(t, acl.Allow, authz.ServiceRead("other", nil))
	require.Equal(t, acl.Allow, authz.NodeRead("n1", nil))
	require.Equal(t, acl.Deny, authz.NodeWrite("n1", nil))
	require.Equal(t, acl.Deny, authz.ACLRead(nil))
}

func TestACLTemplatedPolicy_Errors(t *testing.T) {
	ns1 := acl.NewEnterpriseMetaWithPartition("", "ns1")
	for name, tc := range map[string]struct {
		policy *ACLTemplatedPolicy
		meta   *acl.EnterpriseMeta
		err    string
	}{
		"no template":            {policy: templatedPolicy("", ""), err: "has no TemplateName"},
		"unknown template":       {policy: templatedPolicy("builtin/other", ""), err: "unknown templated policy"},
		"rule in the name":       {policy: templatedPolicy(ACLTemplateService, `x": policy: "read"`), err: "invalid Name"},
		"uppercase name":         {policy: templatedPolicy(ACLTemplateNode, "Node"), err: "invalid Name"},
		"node in a namespace":    {policy: templatedPolicy(ACLTemplateNode, "n1"), meta: &ns1, err: "cannot have this rule"},
		"dns in a namespace":     {policy: templatedPolicy(ACLTemplateDNS, ""), meta: &ns1, err: "cannot have this rule"},
		"service in a namespace": {policy: templatedPolicy(ACLTemplateService, "api"), meta: &ns1},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.policy.Check(tc.meta)
			if tc.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.err)
		})
	}
	_, err := ACLTemplatedPolicies{nil}.Normalize(nil)
	require.ErrorContains(t, err, "is empty")
}

func TestACLTemplatedPolicies_Normalize(t *testing.T) {
	in := ACLTemplatedPolicies{
		templatedPolicy(ACLTemplateService, "api"), templatedPolicy(ACLTemplateDNS, ""),
		templatedPolicy(ACLTemplateService, "api"), templatedPolicy(ACLTemplateService, "web"),
	}
	out, err := in.Normalize(nil)
	require.NoError(t, err)
	require.Equal(t, ACLTemplatedPolicies{in[0], in[1], in[3]}, out)
	out[0].TemplateVariables.Name = "changed"
	require.Equal(t, "api", in[0].TemplateVariables.Name)
}

// TestACLTemplatedPolicies_Hash checks that the templated policies change the
// hash. The replication of tokens and roles compares the hashes.
func TestACLTemplatedPolicies_Hash(t *testing.T) {
	lists := []ACLTemplatedPolicies{
		nil,
		{templatedPolicy(ACLTemplateService, "api")},
		{templatedPolicy(ACLTemplateNode, "api")},
		{templatedPolicy(ACLTemplateService, "ap"), templatedPolicy("i", "")},
	}
	tokens, roles := map[string]bool{}, map[string]bool{}
	for _, list := range lists {
		token := (&ACLToken{AccessorID: "a", TemplatedPolicies: list}).Clone()
		role := (&ACLRole{ID: "r", TemplatedPolicies: list}).Clone()
		require.Equal(t, list, token.TemplatedPolicies)
		require.Equal(t, list, role.TemplatedPolicies)
		tokens[string(token.SetHash(true))] = true
		roles[string(role.SetHash(true))] = true
	}
	require.Len(t, tokens, len(lists))
	require.Len(t, roles, len(lists))
}
