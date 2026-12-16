// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ssoauth

import (
	"context"
	"fmt"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/authmethod"
	"github.com/infrashift/openmiso/internal/go-sso/oidcauth"
)

func validateType(typ string) error {
	if typ != "jwt" && typ != "oidc" {
		return fmt.Errorf("type should be %q or %q", "jwt", "oidc")
	}
	return nil
}

// AuthCodeURL implements authmethod.BrowserValidator.
func (v *Validator) AuthCodeURL(ctx context.Context, redirectURI string, payload any) (string, error) {
	return v.oa.GetAuthCodeURL(ctx, redirectURI, payload)
}

// ValidateCallback implements authmethod.BrowserValidator.
func (v *Validator) ValidateCallback(ctx context.Context, state, code string) (*authmethod.Identity, any, error) {
	claims, payload, err := v.oa.ClaimsFromAuthCode(ctx, state, code)
	if err != nil {
		return nil, nil, err
	}
	return v.identityFromClaims(claims), payload, nil
}

func (v *Validator) ssoEntMetaFromClaims(_ *oidcauth.Claims) *acl.EnterpriseMeta {
	return nil
}

// enterpriseConfig has the keys of the type oidc (ADR-0029).
type enterpriseConfig struct {
	OIDCClientID        string   `json:",omitempty"`
	OIDCClientSecret    string   `json:",omitempty"`
	OIDCScopes          []string `json:",omitempty"`
	OIDCACRValues       []string `json:",omitempty"`
	AllowedRedirectURIs []string `json:",omitempty"`
	VerboseOIDCLogging  bool     `json:",omitempty"`

	// OIDCClientUsePKCE is true when the configuration does not have it.
	OIDCClientUsePKCE *bool `json:",omitempty"`
}

func (c *Config) enterpriseConvertForLibrary(config *oidcauth.Config) {
	config.OIDCClientID, config.OIDCClientSecret = c.OIDCClientID, c.OIDCClientSecret
	config.OIDCScopes = c.OIDCScopes
	config.OIDCACRValues = c.OIDCACRValues
	config.AllowedRedirectURIs = c.AllowedRedirectURIs
	config.VerboseOIDCLogging = c.VerboseOIDCLogging
	if c.OIDCClientUsePKCE != nil {
		config.OIDCClientUsePKCE = *c.OIDCClientUsePKCE
	} else {
		config.OIDCClientUsePKCE = config.Type == oidcauth.TypeOIDC
	}
}
