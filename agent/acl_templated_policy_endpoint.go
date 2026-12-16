// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// The templates are a part of the program (ADR-0032). So the agent gives them
// without an RPC to a server.

// authorizeTemplatedPolicy returns an error if the token of req cannot read the
// ACL data. It puts the tenancy of the request in entMeta.
func (s *HTTPHandlers) authorizeTemplatedPolicy(req *http.Request, entMeta *acl.EnterpriseMeta) error {
	if s.checkACLDisabled() {
		return aclDisabled
	}
	if err := s.parseEntMeta(req, entMeta); err != nil {
		return err
	}
	var secret string
	s.parseToken(req, &secret)

	var authzContext acl.AuthorizerContext
	authz, err := s.agent.delegate.ResolveTokenAndDefaultMeta(secret, entMeta, &authzContext)
	if err != nil {
		return err
	}
	return authz.ToAllowAuthorizer().ACLReadAllowed(&authzContext)
}

// ACLTemplatedPolicyList returns the templates by name.
func (s *HTTPHandlers) ACLTemplatedPolicyList(_ http.ResponseWriter, req *http.Request) (interface{}, error) {
	var entMeta acl.EnterpriseMeta
	if err := s.authorizeTemplatedPolicy(req, &entMeta); err != nil {
		return nil, err
	}
	templates := structs.ACLTemplates()
	out := make(map[string]structs.ACLTemplate, len(templates))
	for _, t := range templates {
		out[t.TemplateName] = t
	}
	return out, nil
}

// ACLTemplatedPolicyRead returns one template.
func (s *HTTPHandlers) ACLTemplatedPolicyRead(_ http.ResponseWriter, req *http.Request) (interface{}, error) {
	var entMeta acl.EnterpriseMeta
	if err := s.authorizeTemplatedPolicy(req, &entMeta); err != nil {
		return nil, err
	}
	return templateOfPath(req, "/v1/acl/templated-policy/name/")
}

// ACLTemplatedPolicyPreview returns the policy that a template makes with the
// variables in the body. It does not write the policy.
func (s *HTTPHandlers) ACLTemplatedPolicyPreview(_ http.ResponseWriter, req *http.Request) (interface{}, error) {
	var entMeta acl.EnterpriseMeta
	if err := s.authorizeTemplatedPolicy(req, &entMeta); err != nil {
		return nil, err
	}
	template, err := templateOfPath(req, "/v1/acl/templated-policy/preview/")
	if err != nil {
		return nil, err
	}

	templated := structs.ACLTemplatedPolicy{TemplateName: template.TemplateName}
	if req.ContentLength != 0 {
		var vars structs.ACLTemplatedPolicyVariables
		if decodeErr := decodeBody(req.Body, &vars); decodeErr != nil {
			return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: fmt.Sprintf("Request decoding failed: %v", decodeErr)}
		}
		templated.TemplateVariables = &vars
	}
	if checkErr := templated.Check(&entMeta); checkErr != nil {
		return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: checkErr.Error()}
	}
	return templated.SyntheticPolicy(&entMeta)
}

// templateOfPath returns the template that the path of req names after prefix.
func templateOfPath(req *http.Request, prefix string) (*structs.ACLTemplate, error) {
	name := strings.TrimPrefix(req.URL.Path, prefix)
	if name == "" {
		return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: "Missing templated policy name"}
	}
	template, ok := structs.ACLTemplateByName(name)
	if !ok {
		return nil, HTTPError{StatusCode: http.StatusNotFound, Reason: fmt.Sprintf("Unknown templated policy %q", name)}
	}
	return &template, nil
}
