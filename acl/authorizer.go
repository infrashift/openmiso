// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/lib/assert"
)

// EnforcementDecision is the result of an Authorizer method.
type EnforcementDecision int

const (
	// Deny tells that a rule applies and that the rule denies the access.
	Deny EnforcementDecision = iota
	// Allow tells that a rule applies and that the rule allows the access.
	Allow
	// Default tells that no rule applies. The default policy, or the next
	// authorizer in the chain, makes the decision.
	Default
)

// String gives the name of the decision.
func (d EnforcementDecision) String() string {
	switch d {
	case Allow:
		return "Allow"
	case Deny:
		return "Deny"
	case Default:
		return "Default"
	default:
		return "Unknown"
	}
}

// Resource is the type of a resource that an ACL rule controls.
type Resource string

// The types of the resources.
const (
	ResourceACL       Resource = "acl"
	ResourceAgent     Resource = "agent"
	ResourceEvent     Resource = "event"
	ResourceIntention Resource = "intention"
	ResourceKey       Resource = "key"
	ResourceKeyring   Resource = "keyring"
	ResourceNode      Resource = "node"
	ResourceOperator  Resource = "operator"
	ResourceMesh      Resource = "mesh"
	ResourceQuery     Resource = "query"
	ResourceService   Resource = "service"
	ResourceSession   Resource = "session"
	ResourcePeering   Resource = "peering"
)

// Authorizer is the interface for policy enforcement.
type Authorizer interface {
	// ACLRead gives the decision to read the ACL objects.
	ACLRead(*AuthorizerContext) EnforcementDecision

	// ACLWrite gives the decision to change the ACL objects.
	ACLWrite(*AuthorizerContext) EnforcementDecision

	// AgentRead gives the decision to read the agent endpoints of a node.
	AgentRead(string, *AuthorizerContext) EnforcementDecision

	// AgentWrite gives the decision to change a node through the agent
	// endpoints.
	AgentWrite(string, *AuthorizerContext) EnforcementDecision

	// EventRead gives the decision to read a user event.
	EventRead(string, *AuthorizerContext) EnforcementDecision

	// EventWrite gives the decision to send a user event.
	EventWrite(string, *AuthorizerContext) EnforcementDecision

	// IntentionDefaultAllow gives the decision to allow a mesh connection that
	// no intention matches.
	IntentionDefaultAllow(*AuthorizerContext) EnforcementDecision

	// IntentionRead gives the decision to read an intention.
	IntentionRead(string, *AuthorizerContext) EnforcementDecision

	// IntentionWrite gives the decision to create, change or delete an
	// intention.
	IntentionWrite(string, *AuthorizerContext) EnforcementDecision

	// KeyList gives the decision to list the keys under a prefix.
	KeyList(string, *AuthorizerContext) EnforcementDecision

	// KeyRead gives the decision to read a key.
	KeyRead(string, *AuthorizerContext) EnforcementDecision

	// KeyWrite gives the decision to write a key.
	KeyWrite(string, *AuthorizerContext) EnforcementDecision

	// KeyWritePrefix gives the decision to write all the keys under a prefix. A
	// rule under the prefix that does not give write denies it.
	KeyWritePrefix(string, *AuthorizerContext) EnforcementDecision

	// KeyringRead gives the decision to read the gossip keyring.
	KeyringRead(*AuthorizerContext) EnforcementDecision

	// KeyringWrite gives the decision to change the gossip keyring.
	KeyringWrite(*AuthorizerContext) EnforcementDecision

	// MeshRead gives the decision to use the mesh functions that read data.
	MeshRead(*AuthorizerContext) EnforcementDecision

	// MeshWrite gives the decision to use the mesh functions that change data.
	MeshWrite(*AuthorizerContext) EnforcementDecision

	// PeeringRead gives the decision to use the peering functions that read
	// data.
	PeeringRead(*AuthorizerContext) EnforcementDecision

	// PeeringWrite gives the decision to use the peering functions that change
	// data.
	PeeringWrite(*AuthorizerContext) EnforcementDecision

	// NodeRead gives the decision to read (discover) a node.
	NodeRead(string, *AuthorizerContext) EnforcementDecision

	// NodeReadAll gives the decision to read (discover) all the nodes.
	NodeReadAll(*AuthorizerContext) EnforcementDecision

	// NodeWrite gives the decision to register or change a node.
	NodeWrite(string, *AuthorizerContext) EnforcementDecision

	// OperatorRead gives the decision to use the operator functions that read
	// data.
	OperatorRead(*AuthorizerContext) EnforcementDecision

	// OperatorWrite gives the decision to use the operator functions that change
	// data.
	OperatorWrite(*AuthorizerContext) EnforcementDecision

	// PreparedQueryRead gives the decision to read the contents of a prepared
	// query. It does not control who can run the query.
	PreparedQueryRead(string, *AuthorizerContext) EnforcementDecision

	// PreparedQueryWrite gives the decision to create, change or delete a
	// prepared query.
	PreparedQueryWrite(string, *AuthorizerContext) EnforcementDecision

	// ServiceRead gives the decision to read a service.
	ServiceRead(string, *AuthorizerContext) EnforcementDecision

	// ServiceReadAll gives the decision to read all the services.
	ServiceReadAll(*AuthorizerContext) EnforcementDecision

	// ServiceWrite gives the decision to register or change a service.
	ServiceWrite(string, *AuthorizerContext) EnforcementDecision

	// ServiceWriteAny gives the decision to write at least one service.
	ServiceWriteAny(*AuthorizerContext) EnforcementDecision

	// SessionRead gives the decision to read the sessions of a node.
	SessionRead(string, *AuthorizerContext) EnforcementDecision

	// SessionWrite gives the decision to create a session for a node.
	SessionWrite(string, *AuthorizerContext) EnforcementDecision

	// Snapshot gives the decision to save and restore snapshots.
	Snapshot(*AuthorizerContext) EnforcementDecision

	// Embedded Interface for Consul Enterprise specific ACL enforcement
	enterpriseAuthorizer

	// ToAllowAuthorizer gives an AllowAuthorizer that wraps the authorizer.
	ToAllowAuthorizer() AllowAuthorizer
}

// AllowAuthorizer wraps an Authorizer and adds the *Allowed methods. Each
// of these methods returns a permission error that names the token.
type AllowAuthorizer struct {
	Authorizer
	AccessorID string
}

// ACLReadAllowed returns an error when the decision to read the ACL objects
// is not Allow.
func (a AllowAuthorizer) ACLReadAllowed(ctx *AuthorizerContext) error {
	if a.ACLRead(ctx) != Allow {
		return PermissionDeniedByACLUnnamed(a, ctx, ResourceACL, AccessRead)
	}
	return nil
}

// ACLWriteAllowed returns an error when the decision to change the ACL
// objects is not Allow.
func (a AllowAuthorizer) ACLWriteAllowed(ctx *AuthorizerContext) error {
	if a.ACLWrite(ctx) != Allow {
		return PermissionDeniedByACLUnnamed(a, ctx, ResourceACL, AccessWrite)
	}
	return nil
}

// AgentReadAllowed returns an error when the decision to read the agent
// endpoints of a node is not Allow.
func (a AllowAuthorizer) AgentReadAllowed(name string, ctx *AuthorizerContext) error {
	if a.AgentRead(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceAgent, AccessRead, name)
	}
	return nil
}

// AgentWriteAllowed returns an error when the decision to change a node
// through the agent endpoints is not Allow.
func (a AllowAuthorizer) AgentWriteAllowed(name string, ctx *AuthorizerContext) error {
	if a.AgentWrite(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceAgent, AccessWrite, name)
	}
	return nil
}

// EventReadAllowed returns an error when the decision to read a user event is
// not Allow.
func (a AllowAuthorizer) EventReadAllowed(name string, ctx *AuthorizerContext) error {
	if a.EventRead(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceEvent, AccessRead, name)
	}
	return nil
}

// EventWriteAllowed returns an error when the decision to send a user event
// is not Allow.
func (a AllowAuthorizer) EventWriteAllowed(name string, ctx *AuthorizerContext) error {
	if a.EventWrite(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceEvent, AccessWrite, name)
	}
	return nil
}

// IntentionDefaultAllowAllowed returns an error when the decision to allow a
// mesh connection that no intention matches is not Allow.
func (a AllowAuthorizer) IntentionDefaultAllowAllowed(ctx *AuthorizerContext) error {
	if a.IntentionDefaultAllow(ctx) != Allow {
		// This is a bit nuanced, in that this isn't set by a rule, but inherited globally
		// TODO(acl-error-enhancements) revisit when we have full accessor info
		return PermissionDeniedError{Cause: "Denied by intention default"}
	}
	return nil
}

// IntentionReadAllowed returns an error when the decision to read an
// intention is not Allow.
func (a AllowAuthorizer) IntentionReadAllowed(name string, ctx *AuthorizerContext) error {
	if a.IntentionRead(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceIntention, AccessRead, name)
	}
	return nil
}

// IntentionWriteAllowed returns an error when the decision to create, change
// or delete an intention is not Allow.
func (a AllowAuthorizer) IntentionWriteAllowed(name string, ctx *AuthorizerContext) error {
	if a.IntentionWrite(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceIntention, AccessWrite, name)
	}
	return nil
}

// KeyListAllowed returns an error when the decision to list the keys under a
// prefix is not Allow.
func (a AllowAuthorizer) KeyListAllowed(name string, ctx *AuthorizerContext) error {
	if a.KeyList(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceKey, AccessList, name)
	}
	return nil
}

// KeyReadAllowed returns an error when the decision to read a key is not
// Allow.
func (a AllowAuthorizer) KeyReadAllowed(name string, ctx *AuthorizerContext) error {
	if a.KeyRead(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceKey, AccessRead, name)
	}
	return nil
}

// KeyWriteAllowed returns an error when the decision to write a key is not
// Allow.
func (a AllowAuthorizer) KeyWriteAllowed(name string, ctx *AuthorizerContext) error {
	if a.KeyWrite(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceKey, AccessWrite, name)
	}
	return nil
}

// KeyWritePrefixAllowed returns an error when the decision to write all the
// keys under a prefix is not Allow.
func (a AllowAuthorizer) KeyWritePrefixAllowed(name string, ctx *AuthorizerContext) error {
	if a.KeyWritePrefix(name, ctx) != Allow {
		// The error does not tell which rule under the prefix denies the
		// write.
		return PermissionDeniedByACL(a, ctx, ResourceKey, AccessWrite, name)
	}
	return nil
}

// KeyringReadAllowed returns an error when the decision to read the gossip
// keyring is not Allow.
func (a AllowAuthorizer) KeyringReadAllowed(ctx *AuthorizerContext) error {
	if a.KeyringRead(ctx) != Allow {
		return PermissionDeniedByACLUnnamed(a, ctx, ResourceKeyring, AccessRead)
	}
	return nil
}

// KeyringWriteAllowed returns an error when the decision to change the gossip
// keyring is not Allow.
func (a AllowAuthorizer) KeyringWriteAllowed(ctx *AuthorizerContext) error {
	if a.KeyringWrite(ctx) != Allow {
		return PermissionDeniedByACLUnnamed(a, ctx, ResourceKeyring, AccessWrite)
	}
	return nil
}

// MeshReadAllowed returns an error when the decision to use the mesh
// functions that read data is not Allow.
func (a AllowAuthorizer) MeshReadAllowed(ctx *AuthorizerContext) error {
	if a.MeshRead(ctx) != Allow {
		return PermissionDeniedByACLUnnamed(a, ctx, ResourceMesh, AccessRead)
	}
	return nil
}

// MeshWriteAllowed returns an error when the decision to use the mesh
// functions that change data is not Allow.
func (a AllowAuthorizer) MeshWriteAllowed(ctx *AuthorizerContext) error {
	if a.MeshWrite(ctx) != Allow {
		return PermissionDeniedByACLUnnamed(a, ctx, ResourceMesh, AccessWrite)
	}
	return nil
}

// PeeringReadAllowed returns an error when the decision to use the peering
// functions that read data is not Allow.
func (a AllowAuthorizer) PeeringReadAllowed(ctx *AuthorizerContext) error {
	if a.PeeringRead(ctx) != Allow {
		return PermissionDeniedByACLUnnamed(a, ctx, ResourcePeering, AccessRead)
	}
	return nil
}

// PeeringWriteAllowed returns an error when the decision to use the peering
// functions that change data is not Allow.
func (a AllowAuthorizer) PeeringWriteAllowed(ctx *AuthorizerContext) error {
	if a.PeeringWrite(ctx) != Allow {
		return PermissionDeniedByACLUnnamed(a, ctx, ResourcePeering, AccessWrite)
	}
	return nil
}

// NodeReadAllowed returns an error when the decision to read (discover) a
// node is not Allow.
func (a AllowAuthorizer) NodeReadAllowed(name string, ctx *AuthorizerContext) error {
	if a.NodeRead(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceNode, AccessRead, name)
	}
	return nil
}

// NodeReadAllAllowed returns an error when the decision to read (discover)
// all the nodes is not Allow.
func (a AllowAuthorizer) NodeReadAllAllowed(ctx *AuthorizerContext) error {
	if a.NodeReadAll(ctx) != Allow {
		// This is only used to gate certain UI functions right now (e.g metrics)
		return PermissionDeniedByACL(a, ctx, ResourceNode, AccessRead, "all nodes")
	}
	return nil
}

// NodeWriteAllowed returns an error when the decision to register or change a
// node is not Allow.
func (a AllowAuthorizer) NodeWriteAllowed(name string, ctx *AuthorizerContext) error {
	if a.NodeWrite(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceNode, AccessWrite, name)
	}
	return nil
}

// OperatorReadAllowed returns an error when the decision to use the operator
// functions that read data is not Allow.
func (a AllowAuthorizer) OperatorReadAllowed(ctx *AuthorizerContext) error {
	if a.OperatorRead(ctx) != Allow {
		return PermissionDeniedByACLUnnamed(a, ctx, ResourceOperator, AccessRead)
	}
	return nil
}

// OperatorWriteAllowed returns an error when the decision to use the operator
// functions that change data is not Allow.
func (a AllowAuthorizer) OperatorWriteAllowed(ctx *AuthorizerContext) error {
	if a.OperatorWrite(ctx) != Allow {
		return PermissionDeniedByACLUnnamed(a, ctx, ResourceOperator, AccessWrite)
	}
	return nil
}

// PreparedQueryReadAllowed returns an error when the decision to read the
// contents of a prepared query is not Allow.
func (a AllowAuthorizer) PreparedQueryReadAllowed(name string, ctx *AuthorizerContext) error {
	if a.PreparedQueryRead(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceQuery, AccessRead, name)
	}
	return nil
}

// PreparedQueryWriteAllowed returns an error when the decision to create,
// change or delete a prepared query is not Allow.
func (a AllowAuthorizer) PreparedQueryWriteAllowed(name string, ctx *AuthorizerContext) error {
	if a.PreparedQueryWrite(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceQuery, AccessWrite, name)
	}
	return nil
}

// ServiceReadAllowed returns an error when the decision to read a service is
// not Allow.
func (a AllowAuthorizer) ServiceReadAllowed(name string, ctx *AuthorizerContext) error {
	if a.ServiceRead(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceService, AccessRead, name)
	}
	return nil
}

// ServiceReadAllAllowed returns an error when the decision to read all the
// services is not Allow.
func (a AllowAuthorizer) ServiceReadAllAllowed(ctx *AuthorizerContext) error {
	if a.ServiceReadAll(ctx) != Allow {
		// This is only used to gate certain UI functions right now (e.g metrics)
		return PermissionDeniedByACL(a, ctx, ResourceService, AccessRead, "all services") // read
	}
	return nil
}

// ServiceWriteAllowed returns an error when the decision to register or
// change a service is not Allow.
func (a AllowAuthorizer) ServiceWriteAllowed(name string, ctx *AuthorizerContext) error {
	if a.ServiceWrite(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceService, AccessWrite, name)
	}
	return nil
}

// ServiceWriteAnyAllowed returns an error when the decision to write at least
// one service is not Allow.
func (a AllowAuthorizer) ServiceWriteAnyAllowed(ctx *AuthorizerContext) error {
	if a.ServiceWriteAny(ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceService, AccessWrite, "any service")
	}
	return nil
}

// SessionReadAllowed returns an error when the decision to read the sessions
// of a node is not Allow.
func (a AllowAuthorizer) SessionReadAllowed(name string, ctx *AuthorizerContext) error {
	if a.SessionRead(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceSession, AccessRead, name)
	}
	return nil
}

// SessionWriteAllowed returns an error when the decision to create a session
// for a node is not Allow.
func (a AllowAuthorizer) SessionWriteAllowed(name string, ctx *AuthorizerContext) error {
	if a.SessionWrite(name, ctx) != Allow {
		return PermissionDeniedByACL(a, ctx, ResourceSession, AccessWrite, name)
	}
	return nil
}

// SnapshotAllowed returns an error when the decision to save and restore
// snapshots is not Allow.
func (a AllowAuthorizer) SnapshotAllowed(ctx *AuthorizerContext) error {
	if a.Snapshot(ctx) != Allow {
		// The snapshot decision is the decision to write the ACL objects.
		return PermissionDeniedByACLUnnamed(a, ctx, ResourceACL, AccessWrite)
	}
	return nil
}

// Enforce gives the decision of authz for one access to one resource. The
// access is "read", "write", "list" or "write-prefix", in any case. Only the
// key resource has "list" and "write-prefix".
func Enforce(authz Authorizer, rsc Resource, segment, access string, ctx *AuthorizerContext) (EnforcementDecision, error) {
	assert.That(authz != nil, "Enforce needs an authorizer")
	lowerAccess := strings.ToLower(access)

	decision, ok := Default, false
	switch lowerAccess {
	case "read":
		decision, ok = enforceRead(authz, rsc, segment, ctx)
	case "write":
		decision, ok = enforceWrite(authz, rsc, segment, ctx)
	case "list":
		if rsc == ResourceKey {
			decision, ok = authz.KeyList(segment, ctx), true
		}
	case "write-prefix":
		if rsc == ResourceKey {
			decision, ok = authz.KeyWritePrefix(segment, ctx), true
		}
	}
	if ok {
		return decision, nil
	}
	if isKnownResource(rsc) {
		return Deny, fmt.Errorf("invalid access level for %s resource: %s", rsc, access)
	}
	if processed, decision, err := enforceEnterprise(authz, rsc, segment, lowerAccess, ctx); processed {
		return decision, err
	}
	return Deny, fmt.Errorf("invalid ACL resource requested: %q", rsc)
}

// isKnownResource reports whether Enforce knows the resource without the
// enterprise resources.
func isKnownResource(rsc Resource) bool {
	switch rsc {
	case ResourceACL, ResourceAgent, ResourceEvent, ResourceIntention, ResourceKey,
		ResourceKeyring, ResourceMesh, ResourceNode, ResourceOperator, ResourceQuery,
		ResourceService, ResourceSession, ResourcePeering:
		return true
	}
	return false
}

// enforceRead gives the read decision for a resource. The second result is
// false when the resource is not known.
func enforceRead(authz Authorizer, rsc Resource, segment string, ctx *AuthorizerContext) (EnforcementDecision, bool) {
	switch rsc {
	case ResourceACL:
		return authz.ACLRead(ctx), true
	case ResourceAgent:
		return authz.AgentRead(segment, ctx), true
	case ResourceEvent:
		return authz.EventRead(segment, ctx), true
	case ResourceIntention:
		return authz.IntentionRead(segment, ctx), true
	case ResourceKey:
		return authz.KeyRead(segment, ctx), true
	case ResourceKeyring:
		return authz.KeyringRead(ctx), true
	case ResourceMesh:
		return authz.MeshRead(ctx), true
	case ResourceNode:
		return authz.NodeRead(segment, ctx), true
	case ResourceOperator:
		return authz.OperatorRead(ctx), true
	case ResourceQuery:
		return authz.PreparedQueryRead(segment, ctx), true
	case ResourceService:
		return authz.ServiceRead(segment, ctx), true
	case ResourceSession:
		return authz.SessionRead(segment, ctx), true
	case ResourcePeering:
		return authz.PeeringRead(ctx), true
	}
	return Default, false
}

// enforceWrite gives the write decision for a resource. The second result is
// false when the resource is not known.
func enforceWrite(authz Authorizer, rsc Resource, segment string, ctx *AuthorizerContext) (EnforcementDecision, bool) {
	switch rsc {
	case ResourceACL:
		return authz.ACLWrite(ctx), true
	case ResourceAgent:
		return authz.AgentWrite(segment, ctx), true
	case ResourceEvent:
		return authz.EventWrite(segment, ctx), true
	case ResourceIntention:
		return authz.IntentionWrite(segment, ctx), true
	case ResourceKey:
		return authz.KeyWrite(segment, ctx), true
	case ResourceKeyring:
		return authz.KeyringWrite(ctx), true
	case ResourceMesh:
		return authz.MeshWrite(ctx), true
	case ResourceNode:
		return authz.NodeWrite(segment, ctx), true
	case ResourceOperator:
		return authz.OperatorWrite(ctx), true
	case ResourceQuery:
		return authz.PreparedQueryWrite(segment, ctx), true
	case ResourceService:
		return authz.ServiceWrite(segment, ctx), true
	case ResourceSession:
		return authz.SessionWrite(segment, ctx), true
	case ResourcePeering:
		return authz.PeeringWrite(ctx), true
	}
	return Default, false
}

// NewAuthorizerFromRules parses the rules with NewPolicyFromSource and
// gives a policy authorizer for the policy.
func NewAuthorizerFromRules(rules string, conf *Config, meta *EnterprisePolicyMeta) (Authorizer, error) {
	policy, err := NewPolicyFromSource(rules, conf, meta)
	if err != nil {
		return nil, err
	}

	return NewPolicyAuthorizer([]*Policy{policy}, conf)
}
