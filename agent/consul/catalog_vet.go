// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/acl/resolver"
	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/types"
)

// catalogPeerWriteMsg is the error message for a client change to catalog data
// that a cluster peer owns. Only the peering stream of the server changes that
// data (CVE-2026-87107).
const catalogPeerWriteMsg = "cannot change peer-imported data: only cluster peering changes it"

// vetNodeIDWithACL applies the ACL policy to a node ID in a write. When the ID
// belongs to a stored node with a different name, the state store removes that
// node and its services and checks. So the token must also have node:write
// on the stored name (CVE-2026-87090).
func vetNodeIDWithACL(
	authz resolver.Result,
	store *state.Store,
	id types.NodeID,
	name string,
	entMeta *acl.EnterpriseMeta,
) error {
	assert.That(store != nil, "the state store must be set")
	assert.That(name != "", "the node name must be set")
	if id == "" {
		return nil
	}
	_, existing, err := store.GetNodeID(id, entMeta, structs.DefaultPeerKeyword)
	if err != nil {
		return fmt.Errorf("node lookup failed: %w", err)
	}
	if existing == nil || strings.EqualFold(existing.Node, name) {
		return nil
	}

	var authzContext acl.AuthorizerContext
	existing.FillAuthzContext(&authzContext)
	return authz.ToAllowAuthorizer().NodeWriteAllowed(existing.Node, &authzContext)
}

// vetStoredCheckWithACL applies the ACL policy to the stored check that a write
// replaces or removes. The token must have write access to the current owner
// of the check. Without this, a token can move the check of a different
// service on the same node to its own service (CVE-2026-115804).
func vetStoredCheckWithACL(authz resolver.Result, store *state.Store, check *structs.HealthCheck) error {
	assert.That(store != nil, "the state store must be set")
	assert.That(check != nil, "the check must not be nil")
	_, existing, err := store.NodeCheck(check.Node, check.CheckID, &check.EnterpriseMeta, structs.DefaultPeerKeyword)
	if err != nil {
		return fmt.Errorf("check lookup failed: %w", err)
	}
	if existing == nil {
		return nil
	}

	var authzContext acl.AuthorizerContext
	existing.FillAuthzContext(&authzContext)
	if existing.ServiceID == "" {
		return authz.ToAllowAuthorizer().NodeWriteAllowed(existing.Node, &authzContext)
	}
	return authz.ToAllowAuthorizer().ServiceWriteAllowed(existing.ServiceName, &authzContext)
}

// vetCheckServiceWithACL applies the ACL policy to the service of a check in a
// transaction. The check uses the name of the stored service. The ServiceName
// field of the request comes from the client, so it is not a safe input.
func vetCheckServiceWithACL(authz resolver.Result, store *state.Store, check *structs.HealthCheck) error {
	assert.That(store != nil, "the state store must be set")
	assert.That(check != nil, "the check must not be nil")
	if check.ServiceID == "" {
		return nil
	}
	_, svc, err := store.NodeService(nil, check.Node, check.ServiceID, &check.EnterpriseMeta, structs.DefaultPeerKeyword)
	if err != nil {
		return fmt.Errorf("service lookup failed: %w", err)
	}
	if svc == nil {
		return fmt.Errorf("unknown service ID %q for check ID %q", check.ServiceID, check.CheckID)
	}

	var authzContext acl.AuthorizerContext
	svc.FillAuthzContext(&authzContext)
	return authz.ToAllowAuthorizer().ServiceWriteAllowed(svc.Service, &authzContext)
}
