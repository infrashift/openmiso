// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"net/http"
	"net/url"
)

// QueryFailoverOptions tells how the query fails over when the local
// datacenter has no healthy nodes.
type QueryFailoverOptions struct {
	// NearestN is the number of remote datacenters to try. The query selects
	// them by their network coordinates.
	NearestN int

	// Datacenters is a fixed list of datacenters to try after NearestN. The
	// query does not try a datacenter two times, so it removes the
	// datacenters of NearestN from this list before it continues.
	Datacenters []string

	// Targets is a fixed list of datacenters and peers to try. Do not use
	// this field together with NearestN or Datacenters.
	Targets []QueryFailoverTarget
}

// QueryDatacenterOptions is the old name of QueryFailoverOptions.
//
// Deprecated: use QueryFailoverOptions instead.
type QueryDatacenterOptions = QueryFailoverOptions

// QueryFailoverTarget is a datacenter or a peer that a failover can try.
type QueryFailoverTarget struct {
	// Peer is a peer to try during failover.
	Peer string

	// Datacenter is a datacenter to try during failover.
	Datacenter string

	// Partition is a partition to try during failover.
	// Note: Only Consul Enterprise has partitions.
	Partition string `json:",omitempty"`

	// Namespace is a namespace to try during failover.
	// Note: Only Consul Enterprise has namespaces.
	Namespace string `json:",omitempty"`
}

// QueryDNSOptions contains the settings for query results that the DNS
// interface sends.
type QueryDNSOptions struct {
	// TTL is the time to live of the DNS results.
	TTL string
}

// ServiceQuery is a query for a set of healthy nodes that have a specified
// service.
type ServiceQuery struct {
	// Service is the service to query.
	Service string

	// SamenessGroup is a sameness group to query. The query first tries the
	// first member of the sameness group. During failover, it tries the
	// subsequent members. Do not use this field together with Failover.
	SamenessGroup string `json:",omitempty"`

	// Namespace is the namespace of the service to query.
	Namespace string `json:",omitempty"`

	// Partition is the partition of the service to query.
	Partition string `json:",omitempty"`

	// Near is the name of a node. The query sorts the results by their
	// distance from this node. The special value `_agent` sorts the results
	// near the agent that sent the request.
	Near string

	// Failover tells what the query does when the local datacenter has no
	// healthy nodes.
	Failover QueryFailoverOptions `json:",omitempty"`

	// IgnoreCheckIDs is an optional list of health check IDs. The query
	// ignores these checks when it finds the healthy nodes. For example, use
	// it in an emergency to ignore a health check that gives false negatives.
	IgnoreCheckIDs []string

	// OnlyPassing makes the query include only the nodes whose health checks
	// all pass. If it is true, a critical or a warning check removes the node.
	OnlyPassing bool

	// Tags is a set of tags that the service must have or must not have. The
	// service must have each tag in this list. If a tag starts with `!`, the
	// service must not have it.
	Tags []string

	// NodeMeta is a map of node metadata fields. The query returns a service
	// entry only if its node has each key and value in this map.
	NodeMeta map[string]string

	// ServiceMeta is a map of service metadata fields. The query returns a
	// service entry only if it has each key and value in this map.
	ServiceMeta map[string]string

	// Connect makes the query return only Connect-capable services, if it is
	// true. These include native services and the proxies of the services
	// that match. If a proxy matches, the constraints of the query (Near,
	// OnlyPassing, and the other fields) apply to the proxy, not to its
	// service. Usually a proxy is directly next to its service, so this is
	// not a problem.
	Connect bool
}

// QueryTemplate contains the arguments for a query template.
type QueryTemplate struct {
	// Type is the type of the query template. Consul supports only
	// `name_prefix_match` now. This field is necessary.
	Type string

	// Regexp is a regular expression to match against the name of the
	// query that runs.
	Regexp string

	// RemoveEmptyTags removes all empty strings from the Tags list of the
	// Service structure, if it is true. Use it when you interpolate an
	// optional tag. A search for an empty tag gives no results.
	RemoveEmptyTags bool
}

// PreparedQueryDefinition defines a complete prepared query.
type PreparedQueryDefinition struct {
	// ID is the UUID of the query. Consul always makes the ID.
	ID string

	// Name is an optional name for the query that the user gives.
	//
	// NOTE: A name decreases the security of each read ACL of this query or
	// service. A user can find nodes with this name without an ACL.
	Name string

	// Session is an optional session. The query expires when this session
	// ends. If this field is empty, the query does not expire.
	Session string

	// Token is the ACL token of the request that made the query. Consul uses
	// it when the query runs. To change the query later, use this token or a
	// token with management privileges.
	Token string

	// Service defines a service query. Other query types can come later.
	Service ServiceQuery

	// DNS has the options for the results of this query that the DNS
	// interface sends.
	DNS QueryDNSOptions

	// Template contains the arguments for a prepared query with a template.
	// If you give a template, other struct fields can have interpolations.
	Template QueryTemplate
}

// PreparedQueryExecuteResponse contains the results of a query.
type PreparedQueryExecuteResponse struct {
	// Service is the service that the query found.
	Service string

	// Namespace is the namespace of the service that the query found.
	Namespace string `json:",omitempty"`

	// Nodes contains the nodes that the query returned.
	Nodes []ServiceEntry

	// DNS has the options for these results in the DNS interface.
	DNS QueryDNSOptions

	// Datacenter is the datacenter that these results came from.
	Datacenter string

	// Failovers is the number of times that the query tried a remote
	// datacenter.
	Failovers int
}

// PreparedQuery gives access to the prepared query endpoints.
type PreparedQuery struct {
	c *Client
}

// PreparedQuery returns a handle to the prepared query endpoints.
func (c *Client) PreparedQuery() *PreparedQuery {
	return &PreparedQuery{c}
}

// Create makes a new prepared query. It returns the ID of the new query.
func (c *PreparedQuery) Create(query *PreparedQueryDefinition, q *WriteOptions) (string, *WriteMeta, error) {
	var out struct{ ID string }
	wm, err := c.c.send(q.Context(), http.MethodPost, "/v1/query", query, &out, q)
	if err != nil {
		return "", nil, err
	}
	return out.ID, wm, nil
}

// Update updates a prepared query that exists.
func (c *PreparedQuery) Update(query *PreparedQueryDefinition, q *WriteOptions) (*WriteMeta, error) {
	return c.c.write("/v1/query/"+url.PathEscape(query.ID), query, nil, q)
}

// List returns all the prepared queries. It always needs a management token.
func (c *PreparedQuery) List(q *QueryOptions) ([]*PreparedQueryDefinition, *QueryMeta, error) {
	return queryValue[[]*PreparedQueryDefinition](q.Context(), c.c, "/v1/query", nil, q)
}

// Get returns the prepared query with the ID queryID.
func (c *PreparedQuery) Get(queryID string, q *QueryOptions) ([]*PreparedQueryDefinition, *QueryMeta, error) {
	return queryValue[[]*PreparedQueryDefinition](q.Context(), c.c, "/v1/query/"+url.PathEscape(queryID), nil, q)
}

// Delete deletes the prepared query with the ID queryID.
func (c *PreparedQuery) Delete(queryID string, q *WriteOptions) (*WriteMeta, error) {
	return c.c.send(q.Context(), http.MethodDelete, "/v1/query/"+url.PathEscape(queryID), nil, nil, q)
}

// Execute runs a prepared query. queryIDOrName is the ID or the name of the
// query.
func (c *PreparedQuery) Execute(queryIDOrName string, q *QueryOptions) (*PreparedQueryExecuteResponse, *QueryMeta, error) {
	return queryValue[*PreparedQueryExecuteResponse](q.Context(), c.c, "/v1/query/"+url.PathEscape(queryIDOrName)+"/execute", nil, q)
}
