// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// Namespace is the configuration of one namespace. Only Consul Enterprise
// uses namespaces.
type Namespace struct {
	// Name is the name of the namespace. It must be unique, and it must be a
	// DNS host name. Consul keeps some names for its own use.
	Name string `json:"Name"`

	// Description is information about the namespace for the user. Consul
	// does not use it.
	Description string `json:"Description,omitempty"`

	// ACLs is the ACL configuration of the namespace. It has its own struct,
	// so that more fields can come later. It can be nil, so that the JSON
	// encoder can omit it.
	ACLs *NamespaceACLConfig `json:"ACLs,omitempty"`

	// Meta is a map of key/value metadata of the namespace.
	Meta map[string]string `json:"Meta,omitempty"`

	// DeletedAt is the time when the server marked the namespace for delete.
	// It can be nil, so that the JSON encoder can omit it.
	DeletedAt *time.Time `json:"DeletedAt,omitempty" alias:"deleted_at"`

	// Partition is the partition that contains the namespace.
	Partition string `json:"Partition,omitempty"`

	// CreateIndex is the Raft index of the create of the namespace.
	CreateIndex uint64 `json:"CreateIndex,omitempty"`

	// ModifyIndex is the Raft index of the last change of the namespace.
	ModifyIndex uint64 `json:"ModifyIndex,omitempty"`
}

// UnmarshalJSON also accepts the snake case name of DeletedAt.
func (n *Namespace) UnmarshalJSON(data []byte) error {
	type Alias Namespace
	aux := struct {
		DeletedAtSnake *time.Time `json:"deleted_at"`
		*Alias
	}{
		Alias: (*Alias)(n),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	if n.DeletedAt == nil && aux.DeletedAtSnake != nil {
		n.DeletedAt = aux.DeletedAtSnake
	}

	return nil
}

// NamespaceACLConfig is the ACL configuration of a namespace.
type NamespaceACLConfig struct {
	// PolicyDefaults are the policies of the parent authorizer of all the
	// tokens in the namespace.
	PolicyDefaults []ACLLink `json:"PolicyDefaults" alias:"policy_defaults"`
	// RoleDefaults are the roles of the parent authorizer of all the tokens
	// in the namespace.
	RoleDefaults []ACLLink `json:"RoleDefaults" alias:"role_defaults"`
}

// UnmarshalJSON also accepts the snake case names of the fields.
func (n *NamespaceACLConfig) UnmarshalJSON(data []byte) error {
	type Alias NamespaceACLConfig
	aux := struct {
		PolicyDefaultsSnake []ACLLink `json:"policy_defaults"`
		RoleDefaultsSnake   []ACLLink `json:"role_defaults"`
		*Alias
	}{
		Alias: (*Alias)(n),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	if n.PolicyDefaults == nil {
		n.PolicyDefaults = append(n.PolicyDefaults, aux.PolicyDefaultsSnake...)
	}
	if n.RoleDefaults == nil {
		n.RoleDefaults = append(n.RoleDefaults, aux.RoleDefaultsSnake...)
	}
	return nil
}

// Namespaces gives access to the namespace endpoints of Consul Enterprise.
type Namespaces struct {
	c *Client
}

// Namespaces returns a handle to the namespace endpoints.
func (c *Client) Namespaces() *Namespaces {
	return &Namespaces{c}
}

// Create makes the namespace ns.
func (n *Namespaces) Create(ns *Namespace, q *WriteOptions) (*Namespace, *WriteMeta, error) {
	if ns.Name == "" {
		return nil, nil, errors.New("must specify a Name for Namespace creation")
	}
	return sendPointer[Namespace](q.Context(), n.c, http.MethodPut, "/v1/namespace", ns, q)
}

// Update changes the namespace ns.
func (n *Namespaces) Update(ns *Namespace, q *WriteOptions) (*Namespace, *WriteMeta, error) {
	if ns.Name == "" {
		return nil, nil, errors.New("must specify a Name for Namespace updating")
	}
	return sendPointer[Namespace](q.Context(), n.c, http.MethodPut, "/v1/namespace/"+ns.Name, ns, q)
}

// Read returns the namespace with the name name. It returns nil if the
// namespace does not exist.
func (n *Namespaces) Read(name string, q *QueryOptions) (*Namespace, *QueryMeta, error) {
	return queryOptionalPointer[Namespace](q.Context(), n.c, "/v1/namespace/"+name, q)
}

// Delete marks the namespace with the name name for delete.
func (n *Namespaces) Delete(name string, q *WriteOptions) (*WriteMeta, error) {
	return n.c.send(q.Context(), http.MethodDelete, "/v1/namespace/"+name, nil, nil, q)
}

// List returns all the namespaces.
func (n *Namespaces) List(q *QueryOptions) ([]*Namespace, *QueryMeta, error) {
	return queryValue[[]*Namespace](q.Context(), n.c, "/v1/namespaces", nil, q)
}
