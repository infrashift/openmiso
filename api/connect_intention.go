// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Intention defines an intention for the Connect service graph. An intention
// allows or denies a Connect connection between two services.
type Intention struct {
	// ID is the UUID of the intention. Consul always makes the ID.
	ID string `json:",omitempty"`

	// Description is a description of this intention for persons. Consul
	// does not read it. Consul only keeps it and sends it in API requests.
	Description string `json:",omitempty"`

	// SourceNS and SourceName are the namespace and the name of the source
	// service. Each of them can be the wildcard `*`, but only the full value
	// can be a wildcard. A partial wildcard is not permitted. The source can
	// also be a service that is not a Consul service, as SourceType tells.
	//
	// DestinationNS and DestinationName are the same, but for the
	// destination service. The same rules apply. The destination is always a
	// Consul service.
	SourceNS, SourceName           string
	DestinationNS, DestinationName string

	// SourcePartition and DestinationPartition cannot be the wildcard `*`.
	// Legacy intentions do not support them.
	SourcePartition      string `json:",omitempty"`
	DestinationPartition string `json:",omitempty"`

	// SourcePeer cannot be the wildcard `*`. Legacy intentions do not support
	// it. Do not use it together with SourcePartition. Both give the same
	// level of tenancy: a partition is local to the cluster, and a peer is
	// remote.
	SourcePeer string `json:",omitempty"`

	// SourceSamenessGroup cannot be the wildcard `*`. Legacy intentions do
	// not support it.
	SourceSamenessGroup string `json:",omitempty"`

	// SourceType is the type of the value for the source.
	SourceType IntentionSourceType

	// Action tells if this intention allows or denies the connection.
	Action IntentionAction `json:",omitempty"`

	// Permissions is the list of the additional L7 attributes of the
	// intention.
	//
	// NOTE: You can change this field only if you change the related
	// `service-intentions` config entry directly.
	Permissions []*IntentionPermission `json:",omitempty"`

	// DefaultAddr is not used.
	//
	// Deprecated: DefaultAddr is not used and a future version can remove it.
	DefaultAddr string `json:",omitempty"`
	// DefaultPort is not used.
	//
	// Deprecated: DefaultPort is not used and a future version can remove it.
	DefaultPort int `json:",omitempty"`

	// Meta is the metadata of the intention. It can have any keys. Consul
	// does not read it, but it sends it in API responses.
	Meta map[string]string `json:",omitempty"`

	// Precedence is the order in which the server applies the intention. The
	// server applies an intention with a larger number first. You can only
	// read this field. The server sets it on each update of the intention.
	Precedence int

	// CreatedAt and UpdatedAt are the times when Consul made and last
	// changed this record.
	CreatedAt, UpdatedAt time.Time

	// Hash is the hash of the contents of the intention.
	//
	// Replication uses it. When a server copies intentions from one
	// datacenter to another, the hash lets it find content changes faster
	// than a check of each field.
	Hash []byte `json:",omitempty"`

	CreateIndex uint64
	ModifyIndex uint64
}

// String returns a description of this intention for persons.
func (i *Intention) String() string {
	var detail string
	switch n := len(i.Permissions); n {
	case 0:
		detail = string(i.Action)
	case 1:
		detail = "1 permission"
	default:
		detail = fmt.Sprintf("%d permissions", n)
	}

	return fmt.Sprintf("%s => %s (%s)",
		i.SourceString(),
		i.DestinationString(),
		detail)
}

// SourceString returns the source as `namespace/name`. If the namespace is
// the default namespace, it returns only the name.
func (i *Intention) SourceString() string {
	return i.partString(i.SourceNS, i.SourceName)
}

// DestinationString returns the destination as `namespace/name`. If the
// namespace is the default namespace, it returns only the name.
func (i *Intention) DestinationString() string {
	return i.partString(i.DestinationNS, i.DestinationName)
}

// partString returns `ns/n`, or only n if ns is empty or the default
// namespace.
func (i *Intention) partString(ns, n string) string {
	if ns != "" && ns != IntentionDefaultNamespace {
		n = ns + "/" + n
	}

	return n
}

// IntentionDefaultNamespace is the default namespace value.
const IntentionDefaultNamespace = "default"

// IntentionAction is the action of the intention. It is `allow` or `deny`.
type IntentionAction string

const (
	// IntentionActionAllow allows the connection.
	IntentionActionAllow IntentionAction = "allow"
	// IntentionActionDeny denies the connection.
	IntentionActionDeny IntentionAction = "deny"
)

// IntentionSourceType is the type of the source of an intention.
type IntentionSourceType string

const (
	// IntentionSourceConsul is a service in the Consul catalog.
	IntentionSourceConsul IntentionSourceType = "miso"
)

// IntentionMatch contains the arguments for the intention match API.
type IntentionMatch struct {
	By    IntentionMatchType
	Names []string
}

// IntentionMatchType is the target of a match request. For example, a match
// by source finds all the intentions that match the given source value.
type IntentionMatchType string

const (
	// IntentionMatchSource matches the source of the intentions.
	IntentionMatchSource IntentionMatchType = "source"
	// IntentionMatchDestination matches the destination of the intentions.
	IntentionMatchDestination IntentionMatchType = "destination"
)

// IntentionCheck contains the arguments for the intention check API. For
// more information, see the IntentionCheck method.
type IntentionCheck struct {
	// Source and Destination are the source and destination values to
	// check. The destination is always a Consul service, but the source can
	// be a different value, as SourceType tells.
	Source, Destination string

	// SourceType is the type of the value for the source.
	SourceType IntentionSourceType
}

// Intentions returns the list of intentions.
func (h *Connect) Intentions(q *QueryOptions) ([]*Intention, *QueryMeta, error) {
	return queryValue[[]*Intention](q.Context(), h.c, "/v1/connect/intentions", nil, q)
}

// IntentionGetExact returns one intention. It finds the intention by its
// unique name, not by its ID. If the intention does not exist, it returns
// nil and no error.
func (h *Connect) IntentionGetExact(source, destination string, q *QueryOptions) (*Intention, *QueryMeta, error) {
	r := h.c.newRequest(http.MethodGet, "/v1/connect/intentions/exact")
	r.setQueryOptions(q)
	r.params.Set("source", source)
	r.params.Set("destination", destination)
	rtt, resp, err := h.c.doRequest(r)
	if err != nil {
		return nil, nil, err
	}
	defer closeResponseBody(resp)
	found, err := requireNotFoundOrOK(resp)
	if err != nil {
		return nil, nil, err
	}

	qm := &QueryMeta{}
	parseQueryMeta(resp, qm)
	qm.RequestTime = rtt
	if !found {
		return nil, qm, nil
	}

	var out Intention
	if err := decodeBody(resp, &out); err != nil {
		return nil, nil, err
	}
	return &out, qm, nil
}

// IntentionGet returns one intention. If the intention does not exist, it
// returns nil and no error.
//
// Deprecated: use IntentionGetExact instead
func (h *Connect) IntentionGet(id string, q *QueryOptions) (*Intention, *QueryMeta, error) {
	return queryOptionalPointer[Intention](q.Context(), h.c, "/v1/connect/intentions/"+url.PathEscape(id), q)
}

// IntentionDeleteExact deletes one intention. It finds the intention by its
// unique name, not by its ID.
func (h *Connect) IntentionDeleteExact(source, destination string, q *WriteOptions) (*WriteMeta, error) {
	return h.sendExact(http.MethodDelete, source, destination, nil, q)
}

// IntentionDelete deletes one intention.
//
// Deprecated: use IntentionDeleteExact instead
func (h *Connect) IntentionDelete(id string, q *WriteOptions) (*WriteMeta, error) {
	return h.c.send(q.Context(), http.MethodDelete, "/v1/connect/intentions/"+url.PathEscape(id), nil, nil, q)
}

// sendExact sends a request with the method method and the body in to the
// endpoint for the intention with the given source and destination. If in is
// nil, the request has no body.
func (h *Connect) sendExact(method, source, destination string, in interface{}, q *WriteOptions) (*WriteMeta, error) {
	r := h.c.newRequest(method, "/v1/connect/intentions/exact")
	r.setWriteOptions(q)
	r.params.Set("source", source)
	r.params.Set("destination", destination)
	r.obj = in
	rtt, resp, err := h.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}
	return &WriteMeta{RequestTime: rtt}, nil
}

// IntentionMatch returns the list of intentions that match a given source or
// destination. The list is in the order of precedence. result[0] has the
// highest precedence. If it matches, it overrides all other rules.
//
// You can match two or more names at the same time. The keys of the result
// map are the given names, with the same case.
func (h *Connect) IntentionMatch(args *IntentionMatch, q *QueryOptions) (map[string][]*Intention, *QueryMeta, error) {
	r := h.c.newRequest(http.MethodGet, "/v1/connect/intentions/match")
	r.setQueryOptions(q)
	r.params.Set("by", string(args.By))
	for _, name := range args.Names {
		r.params.Add("name", name)
	}
	rtt, resp, err := h.c.doRequest(r)
	if err != nil {
		return nil, nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, nil, err
	}

	qm := &QueryMeta{}
	parseQueryMeta(resp, qm)
	qm.RequestTime = rtt

	var out map[string][]*Intention
	if err := decodeBody(resp, &out); err != nil {
		return nil, nil, err
	}
	return out, qm, nil
}

// IntentionCheck returns true if the current intentions and the Consul
// configuration allow a connection from the given source to the given
// destination.
func (h *Connect) IntentionCheck(args *IntentionCheck, q *QueryOptions) (bool, *QueryMeta, error) {
	params := map[string]string{
		"source":      args.Source,
		"destination": args.Destination,
	}
	if args.SourceType != "" {
		params["source-type"] = string(args.SourceType)
	}
	out, qm, err := queryValue[struct{ Allowed bool }](q.Context(), h.c, "/v1/connect/intentions/check", params, q)
	if err != nil {
		return false, nil, err
	}
	return out.Allowed, qm, nil
}

// IntentionUpsert makes an intention, or updates the intention if it exists.
// The Source and Destination values in the structure must not be empty. The
// ID must be empty.
func (h *Connect) IntentionUpsert(ixn *Intention, q *WriteOptions) (*WriteMeta, error) {
	source := maybePrefixNamespaceAndPartition(ixn.SourcePartition, ixn.SourceNS, ixn.SourceName)
	destination := maybePrefixNamespaceAndPartition(ixn.DestinationPartition, ixn.DestinationNS, ixn.DestinationName)
	return h.sendExact(http.MethodPut, source, destination, ixn, q)
}

// maybePrefixNamespaceAndPartition returns name with the partition and the
// namespace in front of it, if they are not empty. If only the namespace is
// empty, it uses the default namespace.
func maybePrefixNamespaceAndPartition(part, ns, name string) string {
	switch {
	case part == "" && ns == "":
		return name
	case part == "":
		return ns + "/" + name
	case ns == "":
		return part + "/" + IntentionDefaultNamespace + "/" + name
	default:
		return part + "/" + ns + "/" + name
	}
}

// IntentionCreate makes a new intention. The ID in the given structure must
// be empty. On success, it returns the ID that the server made.
//
// Deprecated: use IntentionUpsert instead
func (h *Connect) IntentionCreate(ixn *Intention, q *WriteOptions) (string, *WriteMeta, error) {
	var out struct{ ID string }
	wm, err := h.c.send(q.Context(), http.MethodPost, "/v1/connect/intentions", ixn, &out, q)
	if err != nil {
		return "", nil, err
	}
	return out.ID, wm, nil
}

// IntentionUpdate updates an intention that exists. The ID in the given
// structure must not be empty.
//
// Deprecated: use IntentionUpsert instead
func (h *Connect) IntentionUpdate(ixn *Intention, q *WriteOptions) (*WriteMeta, error) {
	return h.c.write("/v1/connect/intentions/"+url.PathEscape(ixn.ID), ixn, nil, q)
}
