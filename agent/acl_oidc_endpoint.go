// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"fmt"
	"net/http"

	"github.com/infrashift/openmiso/agent/structs"
)

// ACLOIDCAuthURL gives the URL that starts an OIDC login in a browser
// (ADR-0029). The request needs no token.
func (s *HTTPHandlers) ACLOIDCAuthURL(_ http.ResponseWriter, req *http.Request) (interface{}, error) {
	if s.checkACLDisabled() {
		return nil, aclDisabled
	}
	args := &structs.ACLOIDCAuthURLRequest{
		Datacenter: s.agent.config().Datacenter,
		Params:     &structs.ACLOIDCAuthURLParams{},
	}
	s.parseDC(req, &args.Datacenter)
	if err := s.parseEntMeta(req, &args.Params.EnterpriseMeta); err != nil {
		return nil, err
	}
	if err := decodeBody(req.Body, args.Params); err != nil {
		return nil, badOIDCRequest(fmt.Sprintf("Failed to decode request body: %v", err))
	}
	if args.Params.AuthMethod == "" || args.Params.RedirectURI == "" {
		return nil, badOIDCRequest("AuthMethod and RedirectURI are required")
	}
	var out structs.ACLOIDCAuthURLResponse
	if err := s.agent.RPC(req.Context(), "ACL.OIDCAuthURL", args, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ACLOIDCCallback completes an OIDC login and gives a new token (ADR-0029). The
// request needs no token.
func (s *HTTPHandlers) ACLOIDCCallback(_ http.ResponseWriter, req *http.Request) (interface{}, error) {
	if s.checkACLDisabled() {
		return nil, aclDisabled
	}
	args := &structs.ACLOIDCCallbackRequest{
		Datacenter: s.agent.config().Datacenter,
		Params:     &structs.ACLOIDCCallbackParams{},
	}
	s.parseDC(req, &args.Datacenter)
	if err := s.parseEntMeta(req, &args.Params.EnterpriseMeta); err != nil {
		return nil, err
	}
	if err := decodeBody(req.Body, args.Params); err != nil {
		return nil, badOIDCRequest(fmt.Sprintf("Failed to decode request body: %v", err))
	}
	if args.Params.AuthMethod == "" || args.Params.State == "" || args.Params.Code == "" {
		return nil, badOIDCRequest("AuthMethod, State and Code are required")
	}
	var out structs.ACLToken
	if err := s.agent.RPC(req.Context(), "ACL.OIDCCallback", args, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func badOIDCRequest(reason string) error {
	return HTTPError{StatusCode: http.StatusBadRequest, Reason: reason}
}
