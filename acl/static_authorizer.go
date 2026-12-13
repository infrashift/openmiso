// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

// staticAuthorizer gives the same decision for each operation. It is the
// base of the default allow, default deny and manage policies.
type staticAuthorizer struct {
	allowManage  bool
	defaultAllow bool
}

// ACLRead gives the decision to read the ACL objects.
func (s staticAuthorizer) ACLRead(*AuthorizerContext) EnforcementDecision {
	if s.allowManage {
		return Allow
	}
	return Deny
}

// ACLWrite gives the decision to change the ACL objects.
func (s staticAuthorizer) ACLWrite(*AuthorizerContext) EnforcementDecision {
	if s.allowManage {
		return Allow
	}
	return Deny
}

// AgentRead gives the decision to read the agent endpoints of a node.
func (s staticAuthorizer) AgentRead(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// AgentWrite gives the decision to change a node through the agent endpoints.
func (s staticAuthorizer) AgentWrite(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// EventRead gives the decision to read a user event.
func (s staticAuthorizer) EventRead(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// EventWrite gives the decision to send a user event.
func (s staticAuthorizer) EventWrite(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// IntentionDefaultAllow gives the decision to allow a mesh connection that no
// intention matches.
func (s staticAuthorizer) IntentionDefaultAllow(*AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// IntentionRead gives the decision to read an intention.
func (s staticAuthorizer) IntentionRead(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// IntentionWrite gives the decision to create, change or delete an intention.
func (s staticAuthorizer) IntentionWrite(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// KeyRead gives the decision to read a key.
func (s staticAuthorizer) KeyRead(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// KeyList gives the decision to list the keys under a prefix.
func (s staticAuthorizer) KeyList(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// KeyWrite gives the decision to write a key.
func (s staticAuthorizer) KeyWrite(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// KeyWritePrefix gives the decision to write all the keys under a prefix. A
// rule under the prefix that does not give write denies it.
func (s staticAuthorizer) KeyWritePrefix(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// KeyringRead gives the decision to read the gossip keyring.
func (s staticAuthorizer) KeyringRead(*AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// KeyringWrite gives the decision to change the gossip keyring.
func (s staticAuthorizer) KeyringWrite(*AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// NodeRead gives the decision to read (discover) a node.
func (s staticAuthorizer) NodeRead(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// NodeReadAll gives the decision to read (discover) all the nodes.
func (s staticAuthorizer) NodeReadAll(*AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// NodeWrite gives the decision to register or change a node.
func (s staticAuthorizer) NodeWrite(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// MeshRead gives the decision to use the mesh functions that read data.
func (s staticAuthorizer) MeshRead(*AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// MeshWrite gives the decision to use the mesh functions that change data.
func (s staticAuthorizer) MeshWrite(*AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// PeeringRead gives the decision to use the peering functions that read data.
func (s staticAuthorizer) PeeringRead(*AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// PeeringWrite gives the decision to use the peering functions that change
// data.
func (s staticAuthorizer) PeeringWrite(*AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// OperatorRead gives the decision to use the operator functions that read
// data.
func (s staticAuthorizer) OperatorRead(*AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// OperatorWrite gives the decision to use the operator functions that change
// data.
func (s staticAuthorizer) OperatorWrite(*AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// PreparedQueryRead gives the decision to read the contents of a prepared
// query. It does not control who can run the query.
func (s staticAuthorizer) PreparedQueryRead(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// PreparedQueryWrite gives the decision to create, change or delete a
// prepared query.
func (s staticAuthorizer) PreparedQueryWrite(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// ServiceRead gives the decision to read a service.
func (s staticAuthorizer) ServiceRead(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// ServiceReadAll gives the decision to read all the services.
func (s staticAuthorizer) ServiceReadAll(*AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// ServiceWrite gives the decision to register or change a service.
func (s staticAuthorizer) ServiceWrite(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// ServiceWriteAny gives the decision to write at least one service.
func (s staticAuthorizer) ServiceWriteAny(*AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// SessionRead gives the decision to read the sessions of a node.
func (s staticAuthorizer) SessionRead(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// SessionWrite gives the decision to create a session for a node.
func (s staticAuthorizer) SessionWrite(string, *AuthorizerContext) EnforcementDecision {
	if s.defaultAllow {
		return Allow
	}
	return Deny
}

// Snapshot gives the decision to save and restore snapshots.
func (s staticAuthorizer) Snapshot(_ *AuthorizerContext) EnforcementDecision {
	if s.allowManage {
		return Allow
	}
	return Deny
}

// ToAllowAuthorizer gives an AllowAuthorizer that wraps the authorizer.
func (s staticAuthorizer) ToAllowAuthorizer() AllowAuthorizer {
	return AllowAuthorizer{Authorizer: s}
}

// AllowAll returns an Authorizer that allows all operations, but not the
// management operations.
func AllowAll() Authorizer {
	return staticAuthorizer{allowManage: false, defaultAllow: true}
}

// DenyAll returns an Authorizer that denies all operations.
func DenyAll() Authorizer {
	return staticAuthorizer{allowManage: false, defaultAllow: false}
}

// ManageAll returns an Authorizer that allows all operations, also the
// management operations.
func ManageAll() Authorizer {
	return staticAuthorizer{allowManage: true, defaultAllow: true}
}

// RootAuthorizer gives the static authorizer for a root policy name:
// "allow", "deny" or "manage". For a different name it gives nil.
func RootAuthorizer(id string) Authorizer {
	switch id {
	case "allow":
		return AllowAll()
	case "deny":
		return DenyAll()
	case "manage":
		return ManageAll()
	default:
		return nil
	}
}
