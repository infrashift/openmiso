// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// PeeringState is the state of a peering.
type PeeringState string

const (
	// PeeringStateUndefined is the value of a PeeringState that a write does
	// not set.
	PeeringStateUndefined PeeringState = "UNDEFINED"

	// PeeringStatePending is the state of a peering after GenerateToken
	// made a peering token. The peering stays pending until the peer uses
	// the token to dial the local cluster.
	PeeringStatePending PeeringState = "PENDING"

	// PeeringStateEstablishing is the state of a peering that Establish
	// starts with a peering token. It is the first state of the dialer.
	PeeringStateEstablishing PeeringState = "ESTABLISHING"

	// PeeringStateActive is the state of a peering with an active and
	// healthy connection.
	PeeringStateActive PeeringState = "ACTIVE"

	// PeeringStateFailing is the state of a peering with an interrupted
	// connection that did not stop.
	PeeringStateFailing PeeringState = "FAILING"

	// PeeringStateDeleting is the state of a peering that the server marked
	// for delete. The delete is in progress.
	PeeringStateDeleting PeeringState = "DELETING"

	// PeeringStateTerminated is the state of a peering that the peer
	// removed.
	PeeringStateTerminated PeeringState = "TERMINATED"
)

// PeeringRemoteInfo is the data of the remote peer.
type PeeringRemoteInfo struct {
	// Partition is the partition of the remote peer.
	Partition string
	// Datacenter is the datacenter of the remote peer.
	Datacenter string
	Locality   *Locality `json:",omitempty"`
}

// Locality is the location of an entity.
type Locality struct {
	// Region is the region of the zone.
	Region string

	// Zone is the zone of the entity.
	Zone string
}

// Peering is a peering with a remote cluster.
type Peering struct {
	// ID is a UUID of the peering. It is unique in the datacenter.
	ID string
	// Name is the local name of the peering.
	Name string
	// Partition is the local partition that connects to the peer.
	Partition string `json:",omitempty"`
	// DeletedAt is the time when the server marked the peering for delete.
	DeletedAt *time.Time `json:",omitempty" alias:"deleted_at"`
	// Meta is a map of string keys to string values.
	Meta map[string]string `json:",omitempty"`
	// State is the PeeringState of the peering.
	State PeeringState
	// PeerID is the ID that the peer gave to this peering. The dialer sends
	// it to the peer, so that the peer knows the dialer.
	PeerID string `json:",omitempty"`
	// PeerCAPems contains all the CA certificates of the remote peer.
	PeerCAPems []string `json:",omitempty"`
	// PeerServerName is the TLS name of the remote server.
	PeerServerName string `json:",omitempty"`
	// PeerServerAddresses contains all the addresses of the remote peer.
	PeerServerAddresses []string `json:",omitempty"`
	// StreamStatus is the status of the stream. The server calculates it
	// when it reads the peering.
	StreamStatus PeeringStreamStatus
	// CreateIndex is the Raft index of the create of the peering.
	CreateIndex uint64
	// ModifyIndex is the Raft index of the last change of the peering.
	ModifyIndex uint64
	// Remote contains the metadata of the remote peer.
	Remote PeeringRemoteInfo
}

// PeeringStreamStatus is the status of the stream of a peering.
type PeeringStreamStatus struct {
	// ImportedServices are the services that this peering imports.
	ImportedServices []string
	// ExportedServices are the services that this peering exports.
	ExportedServices []string
	// LastHeartbeat is the time of the last heartbeat message.
	LastHeartbeat *time.Time
	// LastReceive is the time of the last received message, with or
	// without an error.
	LastReceive *time.Time
	// LastSend is the time of the last sent message, with or without an
	// error.
	LastSend *time.Time
}

// PeeringReadResponse is the response of a peering read.
type PeeringReadResponse struct {
	Peering *Peering
}

// PeeringGenerateTokenRequest is the request of GenerateToken.
type PeeringGenerateTokenRequest struct {
	// PeerName is the name of the remote peer.
	PeerName string
	// Partition is the partition of the peering.
	Partition string `json:",omitempty"`
	// Meta is a map of string keys to string values.
	Meta map[string]string `json:",omitempty"`
	// ServerExternalAddresses are the addresses that the token contains.
	// Use them for load balancers or external IP addresses of the servers.
	// They replace the server addresses of the "consul" service.
	ServerExternalAddresses []string `json:",omitempty"`
}

// PeeringGenerateTokenResponse is the response of GenerateToken.
type PeeringGenerateTokenResponse struct {
	// PeeringToken is an opaque string. The remote peer uses it to complete
	// the start of the peering.
	PeeringToken string
}

// PeeringEstablishRequest is the request of Establish.
type PeeringEstablishRequest struct {
	// PeerName is the name of the remote peer.
	PeerName string
	// PeeringToken is the token from GenerateToken of the peer.
	PeeringToken string `json:",omitempty"`
	// Partition is the partition of the peering.
	Partition string `json:",omitempty"`
	// Meta is a map of string keys to string values.
	Meta map[string]string `json:",omitempty"`
}

// PeeringEstablishResponse is the empty response of Establish.
type PeeringEstablishResponse struct{}

// PeeringListRequest is the request of a peering list. It has no fields
// now. It lets the list get options later.
type PeeringListRequest struct{}

// Peerings gives access to the peering endpoints.
type Peerings struct {
	c *Client
}

// Peerings returns a handle to the peering endpoints.
func (c *Client) Peerings() *Peerings {
	return &Peerings{c: c}
}

// Read returns the peering with the name name. It returns nil if the
// peering does not exist.
func (p *Peerings) Read(ctx context.Context, name string, q *QueryOptions) (*Peering, *QueryMeta, error) {
	if name == "" {
		return nil, nil, errors.New("peering name cannot be empty")
	}
	return queryOptionalPointer[Peering](ctx, p.c, "/v1/peering/"+name, q)
}

// Delete marks the peering with the name name for delete.
func (p *Peerings) Delete(ctx context.Context, name string, q *WriteOptions) (*WriteMeta, error) {
	if name == "" {
		return nil, errors.New("peering name cannot be empty")
	}
	return p.c.send(ctx, http.MethodDelete, "/v1/peering/"+name, nil, nil, q)
}

// GenerateToken makes a peering token for the remote peer g.PeerName. The
// remote cluster gives the token to Establish.
func (p *Peerings) GenerateToken(ctx context.Context, g PeeringGenerateTokenRequest, wq *WriteOptions) (*PeeringGenerateTokenResponse, *WriteMeta, error) {
	if g.PeerName == "" {
		return nil, nil, errors.New("peer name cannot be empty")
	}
	return sendPointer[PeeringGenerateTokenResponse](ctx, p.c, http.MethodPost, "/v1/peering/token", g, wq)
}

// Establish starts a peering with the token that the remote cluster made
// with GenerateToken.
func (p *Peerings) Establish(ctx context.Context, i PeeringEstablishRequest, wq *WriteOptions) (*PeeringEstablishResponse, *WriteMeta, error) {
	return sendPointer[PeeringEstablishResponse](ctx, p.c, http.MethodPost, "/v1/peering/establish", i, wq)
}

// List returns all the peerings.
func (p *Peerings) List(ctx context.Context, q *QueryOptions) ([]*Peering, *QueryMeta, error) {
	return queryValue[[]*Peering](ctx, p.c, "/v1/peerings", nil, q)
}
