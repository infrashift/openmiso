// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"github.com/stretchr/testify/mock"

	"github.com/infrashift/openmiso/lib/assert"
)

// MockAuthorizer is an Authorizer for tests. A test gives the result of each
// method with the testify mock API.
type MockAuthorizer struct {
	mock.Mock
}

// decision returns the first result of a mocked call. The test that sets up
// the mock must give an EnforcementDecision.
func decision(ret mock.Arguments) EnforcementDecision {
	d, ok := ret.Get(0).(EnforcementDecision)
	assert.That(ok, "the mock must return an EnforcementDecision")
	return d
}

// NamespaceRead gives the decision to read a namespace.
func (m *MockAuthorizer) NamespaceRead(s string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(s, ctx))
}

// NamespaceWrite gives the decision to change a namespace.
func (m *MockAuthorizer) NamespaceWrite(s string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(s, ctx))
}

// ACLRead gives the decision to read the ACL objects.
func (m *MockAuthorizer) ACLRead(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// ACLWrite gives the decision to change the ACL objects.
func (m *MockAuthorizer) ACLWrite(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// AgentRead gives the decision to read the agent endpoints of a node.
func (m *MockAuthorizer) AgentRead(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// AgentWrite gives the decision to change a node through the agent endpoints.
func (m *MockAuthorizer) AgentWrite(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// EventRead gives the decision to read a user event.
func (m *MockAuthorizer) EventRead(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// EventWrite gives the decision to send a user event.
func (m *MockAuthorizer) EventWrite(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// IntentionDefaultAllow gives the decision to allow a mesh connection that no
// intention matches.
func (m *MockAuthorizer) IntentionDefaultAllow(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// IntentionRead gives the decision to read an intention.
func (m *MockAuthorizer) IntentionRead(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// IntentionWrite gives the decision to create, change or delete an intention.
func (m *MockAuthorizer) IntentionWrite(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// KeyList gives the decision to list the keys under a prefix.
func (m *MockAuthorizer) KeyList(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// KeyRead gives the decision to read a key.
func (m *MockAuthorizer) KeyRead(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// KeyWrite gives the decision to write a key.
func (m *MockAuthorizer) KeyWrite(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// KeyWritePrefix gives the decision to write all the keys under a prefix. A
// rule under the prefix that does not give write denies it.
func (m *MockAuthorizer) KeyWritePrefix(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// KeyringRead gives the decision to read the gossip keyring.
func (m *MockAuthorizer) KeyringRead(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// KeyringWrite gives the decision to change the gossip keyring.
func (m *MockAuthorizer) KeyringWrite(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// NodeRead gives the decision to read (discover) a node.
func (m *MockAuthorizer) NodeRead(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// NodeReadAll gives the decision to read (discover) all the nodes.
func (m *MockAuthorizer) NodeReadAll(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// NodeWrite gives the decision to register or change a node.
func (m *MockAuthorizer) NodeWrite(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// MeshRead gives the decision to use the mesh functions that read data.
func (m *MockAuthorizer) MeshRead(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// MeshWrite gives the decision to use the mesh functions that change data.
func (m *MockAuthorizer) MeshWrite(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// PeeringRead gives the decision to use the peering functions that read data.
func (m *MockAuthorizer) PeeringRead(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// PeeringWrite gives the decision to use the peering functions that change
// data.
func (m *MockAuthorizer) PeeringWrite(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// OperatorRead gives the decision to use the operator functions that read
// data.
func (m *MockAuthorizer) OperatorRead(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// OperatorWrite gives the decision to use the operator functions that change
// data.
func (m *MockAuthorizer) OperatorWrite(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// PreparedQueryRead gives the decision to read the contents of a prepared
// query. It does not control who can run the query.
func (m *MockAuthorizer) PreparedQueryRead(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// PreparedQueryWrite gives the decision to create, change or delete a
// prepared query.
func (m *MockAuthorizer) PreparedQueryWrite(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// ServiceRead gives the decision to read a service.
func (m *MockAuthorizer) ServiceRead(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// ServiceReadAll gives the decision to read all the services.
func (m *MockAuthorizer) ServiceReadAll(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// ServiceWrite gives the decision to register or change a service.
func (m *MockAuthorizer) ServiceWrite(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// ServiceWriteAny gives the decision to write at least one service.
func (m *MockAuthorizer) ServiceWriteAny(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// SessionRead gives the decision to read the sessions of a node.
func (m *MockAuthorizer) SessionRead(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// SessionWrite gives the decision to create a session for a node.
func (m *MockAuthorizer) SessionWrite(segment string, ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(segment, ctx))
}

// Snapshot gives the decision to save and restore snapshots.
func (m *MockAuthorizer) Snapshot(ctx *AuthorizerContext) EnforcementDecision {
	return decision(m.Called(ctx))
}

// ToAllowAuthorizer gives an AllowAuthorizer that wraps the authorizer.
func (p *MockAuthorizer) ToAllowAuthorizer() AllowAuthorizer {
	return AllowAuthorizer{Authorizer: p}
}
