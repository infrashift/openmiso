// SPDX-License-Identifier: MPL-2.0

package structs

import "github.com/infrashift/openmiso/acl"

// ACLOIDCAuthURLParams are the parameters that start an OIDC login (ADR-0029).
type ACLOIDCAuthURLParams struct {
	AuthMethod  string
	RedirectURI string
	ClientNonce string            `json:",omitempty"`
	Meta        map[string]string `json:",omitempty"`
	acl.EnterpriseMeta
}

// ACLOIDCAuthURLRequest is the request for the authorization URL.
type ACLOIDCAuthURLRequest struct {
	Params     *ACLOIDCAuthURLParams
	Datacenter string // The datacenter of the login
	WriteRequest
}

// RequestDatacenter gives the datacenter of the login.
func (r *ACLOIDCAuthURLRequest) RequestDatacenter() string {
	return r.Datacenter
}

// ACLOIDCAuthURLResponse has the URL that the user opens in a browser.
type ACLOIDCAuthURLResponse struct {
	AuthURL string
}

// ACLOIDCCallbackParams are the parameters that complete an OIDC login. The
// provider gives the state and the code to the redirect URI.
type ACLOIDCCallbackParams struct {
	AuthMethod  string
	State       string
	Code        string
	ClientNonce string `json:",omitempty"`
	acl.EnterpriseMeta
}

// ACLOIDCCallbackRequest is the request that completes an OIDC login.
type ACLOIDCCallbackRequest struct {
	Params     *ACLOIDCCallbackParams
	Datacenter string // The datacenter of the login
	WriteRequest
}

// RequestDatacenter gives the datacenter of the login.
func (r *ACLOIDCCallbackRequest) RequestDatacenter() string {
	return r.Datacenter
}
