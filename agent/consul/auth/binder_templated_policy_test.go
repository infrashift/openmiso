// SPDX-License-Identifier: MPL-2.0

package auth

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/consul/authmethod"
	"github.com/infrashift/openmiso/agent/structs"
)

func templateVars(name string) *structs.ACLTemplatedPolicyVariables {
	return &structs.ACLTemplatedPolicyVariables{Name: name}
}

func TestBinder_TemplatedPolicies(t *testing.T) {
	store := testStateStore(t)
	binder := &Binder{store: store}
	method := &structs.ACLAuthMethod{Name: "test-auth-method", Type: "testing"}
	require.NoError(t, store.ACLAuthMethodSet(0, method))
	rule := func(selector, template string, vars *structs.ACLTemplatedPolicyVariables) *structs.ACLBindingRule {
		return &structs.ACLBindingRule{
			ID: generateID(t), AuthMethod: method.Name, Selector: selector,
			BindType: structs.BindingRuleBindTypeTemplatedPolicy, BindName: template, BindVars: vars,
		}
	}
	require.NoError(t, store.ACLBindingRuleBatchSet(0, structs.ACLBindingRules{
		rule("team==a", structs.ACLTemplateService, templateVars("a-${app}")),
		rule("team==b", structs.ACLTemplateNode, templateVars("${app}")),
	}))

	bind := func(team, app string) (*Bindings, error) {
		return binder.Bind(method, &authmethod.Identity{
			SelectableFields: map[string]string{"team": team},
			ProjectedVars:    map[string]string{"app": app},
		})
	}
	bindings, err := bind("a", "web")
	require.NoError(t, err)
	require.False(t, bindings.None())
	require.Equal(t, structs.ACLTemplatedPolicies{
		{TemplateName: structs.ACLTemplateService, TemplateVariables: templateVars("a-web")},
	}, bindings.TemplatedPolicies)

	_, err = bind("b", "Not Valid")
	require.ErrorContains(t, err, "invalid Name")
}

func TestCheckBindVars(t *testing.T) {
	for name, tc := range map[string]struct {
		template string
		vars     *structs.ACLTemplatedPolicyVariables
		err      string
	}{
		"correct":            {template: structs.ACLTemplateService, vars: templateVars("a-${app}")},
		"no variables":       {template: structs.ACLTemplateDNS},
		"missing variable":   {template: structs.ACLTemplateService, err: "needs the variable"},
		"unknown variable":   {template: structs.ACLTemplateService, vars: templateVars("${x}"), err: "x"},
		"variable for none":  {template: structs.ACLTemplateDNS, vars: templateVars("a"), err: "has no variables"},
		"template from user": {template: "builtin/${app}", err: "unknown templated policy"},
	} {
		t.Run(name, func(t *testing.T) {
			err := CheckBindVars(tc.template, tc.vars, []string{"app"})
			if tc.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.err)
		})
	}
}

func TestTokenWriter_TemplatedPolicies(t *testing.T) {
	aclCache := &MockACLCache{}
	aclCache.On("RemoveIdentityWithSecretToken", mock.Anything)
	writer := buildTokenWriter(testStateStore(t), aclCache)

	web := &structs.ACLTemplatedPolicy{TemplateName: structs.ACLTemplateService, TemplateVariables: templateVars("web")}
	token, err := writer.Create(&structs.ACLToken{TemplatedPolicies: structs.ACLTemplatedPolicies{web, web}}, false)
	require.NoError(t, err)
	require.Equal(t, structs.ACLTemplatedPolicies{web}, token.TemplatedPolicies)

	_, err = writer.Create(&structs.ACLToken{TemplatedPolicies: structs.ACLTemplatedPolicies{{TemplateName: "x"}}}, false)
	require.ErrorContains(t, err, "unknown templated policy")
}
