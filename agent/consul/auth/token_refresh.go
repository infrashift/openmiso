// SPDX-License-Identifier: MPL-2.0

package auth

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/authmethod"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// RefreshToken gives a login token a new expiration time (ADR-0036). The
// identity must come from a new check of a bearer token by the auth method
// that made the login token. The binding rules must give the identity the same
// grants as the login token has. So a refresh never changes what a token can
// do.
func (l *Login) RefreshToken(secretID string, identity *authmethod.Identity, authMethod *structs.ACLAuthMethod) (*structs.ACLToken, error) {
	assert.That(identity != nil && authMethod != nil, "a refresh needs a verified identity and its auth method")
	bindings, err := l.binder.Bind(authMethod, identity)
	switch {
	case err != nil:
		return nil, err
	case bindings.None():
		return nil, acl.ErrPermissionDenied
	}
	return l.writer.Refresh(secretID, authMethod, bindings)
}

// Refresh sets the expiration time of a login token to now plus the
// MaxTokenTTL of the auth method. It never makes the expiration time earlier.
// The token keeps its secret, its accessor and its grants. A token without an
// expiration time, or an auth method without MaxTokenTTL, gives the token as it
// is. The reply has the time from now to the expiration time in ExpirationTTL.
func (w *TokenWriter) Refresh(secretID string, authMethod *structs.ACLAuthMethod, bindings *Bindings) (*structs.ACLToken, error) {
	match, err := w.loginTokenOf(secretID, authMethod)
	if err != nil {
		return nil, err
	}
	same, err := w.sameGrants(match, bindings)
	switch {
	case err != nil:
		return nil, err
	case !same:
		return nil, acl.PermissionDeniedError{Cause: "the binding rules give other grants than the token has: log in again"}
	}
	if !match.HasExpirationTime() || authMethod.MaxTokenTTL <= 0 {
		return match, nil
	}
	if writeErr := w.checkCanWriteToken(match); writeErr != nil {
		return nil, writeErr
	}

	now := time.Now()
	expiry := now.Add(authMethod.MaxTokenTTL)
	if expiry.Before(*match.ExpirationTime) {
		expiry = *match.ExpirationTime
	}
	token := match.Clone()
	token.ExpirationTime = &expiry
	updated, err := w.write(token, match, false)
	if err != nil {
		return nil, err
	}
	reply := updated.Clone()
	reply.ExpirationTTL = expiry.Sub(now)
	return reply, nil
}

// loginTokenOf gives the token with the secret. The token must be valid now,
// and the auth method must have made it.
func (w *TokenWriter) loginTokenOf(secretID string, authMethod *structs.ACLAuthMethod) (*structs.ACLToken, error) {
	_, match, err := w.Store.ACLTokenGetBySecret(nil, secretID, nil)
	switch {
	case err != nil:
		return nil, fmt.Errorf("failed acl token lookup by secret: %w", err)
	case match == nil || match.IsExpired(time.Now()):
		return nil, fmt.Errorf("cannot find the token to refresh: %w", acl.ErrNotFound)
	}
	var methodMeta structs.ACLAuthMethodEnterpriseMeta
	methodMeta.FillWithEnterpriseMeta(&authMethod.EnterpriseMeta)
	if match.AuthMethod != authMethod.Name || match.AuthMethodNamespace != methodMeta.AuthMethodNamespace {
		return nil, acl.PermissionDeniedError{Cause: fmt.Sprintf("the auth method %q did not make the token", authMethod.Name)}
	}
	return match, nil
}

// sameGrants tells if the bindings give the same grants as the token has, in
// the same namespace. The order of the grants does not change the result.
func (w *TokenWriter) sameGrants(token *structs.ACLToken, bindings *Bindings) (bool, error) {
	if !token.IsSame(&bindings.EnterpriseMeta) {
		return false, nil
	}
	roles, err := w.normalizeRoleLinks(bindings.Roles, &bindings.EnterpriseMeta)
	if err != nil {
		return false, err
	}
	want := grantsOf(roles, bindings.ServiceIdentities, bindings.NodeIdentities, bindings.TemplatedPolicies)
	have := grantsOf(token.Roles, token.ServiceIdentities, token.NodeIdentities, token.TemplatedPolicies)
	return slices.Equal(want, have), nil
}

// grantsOf gives one sorted key for each grant, without duplicates. A role
// key has the role ID, because a token does not keep the role name.
func grantsOf(
	roles []structs.ACLTokenRoleLink,
	services structs.ACLServiceIdentities,
	nodes structs.ACLNodeIdentities,
	templated structs.ACLTemplatedPolicies,
) []string {
	keys := make([]string, 0, len(roles)+len(services)+len(nodes)+len(templated))
	for _, link := range roles {
		keys = append(keys, "role\x00"+link.ID)
	}
	for _, id := range services {
		dcs := slices.Clone(id.Datacenters)
		slices.Sort(dcs)
		keys = append(keys, "service\x00"+id.ServiceName+"\x00"+strings.Join(dcs, "\x00"))
	}
	for _, id := range nodes {
		keys = append(keys, "node\x00"+id.NodeName+"\x00"+id.Datacenter)
	}
	for _, policy := range templated {
		name := ""
		if policy.TemplateVariables != nil {
			name = policy.TemplateVariables.Name
		}
		keys = append(keys, "templated\x00"+policy.TemplateName+"\x00"+name)
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}
