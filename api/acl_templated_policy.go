// SPDX-License-Identifier: MPL-2.0

package api

import "net/http"

// ACLTemplatedPolicy gives a token or a role the rules of a built-in template.
type ACLTemplatedPolicy struct {
	TemplateName      string
	TemplateVariables *ACLTemplatedPolicyVariables `json:",omitempty"`
}

// ACLTemplatedPolicyVariables has the values of the variables of a template.
type ACLTemplatedPolicyVariables struct {
	Name string `json:",omitempty"`
}

// ACLTemplatedPolicyResponse is a built-in template.
type ACLTemplatedPolicyResponse struct {
	TemplateName string
	// Schema is the JSON schema of the variables. It is empty for a template
	// without variables.
	Schema string
	// Template is the text of the rules.
	Template string
}

// TemplatedPolicyList returns the built-in templates by name.
func (a *ACL) TemplatedPolicyList(q *QueryOptions) (map[string]ACLTemplatedPolicyResponse, *QueryMeta, error) {
	return queryValue[map[string]ACLTemplatedPolicyResponse](q.Context(), a.c, "/v1/acl/templated-policies", nil, q)
}

// TemplatedPolicyReadByName returns the template with the name. It returns nil if
// the template does not exist.
func (a *ACL) TemplatedPolicyReadByName(name string, q *QueryOptions) (*ACLTemplatedPolicyResponse, *QueryMeta, error) {
	return queryOptionalPointer[ACLTemplatedPolicyResponse](q.Context(), a.c, "/v1/acl/templated-policy/name/"+name, q)
}

// TemplatedPolicyPreview returns the policy that the template makes. The server
// does not write the policy.
func (a *ACL) TemplatedPolicyPreview(tp *ACLTemplatedPolicy, q *WriteOptions) (*ACLPolicy, *WriteMeta, error) {
	vars := tp.TemplateVariables
	if vars == nil {
		vars = &ACLTemplatedPolicyVariables{}
	}
	return sendPointer[ACLPolicy](q.Context(), a.c, http.MethodPost, "/v1/acl/templated-policy/preview/"+tp.TemplateName, vars, q)
}
