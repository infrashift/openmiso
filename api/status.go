// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

// Status gives access to the status endpoints.
type Status struct {
	c *Client
}

// Status returns a handle to the status endpoints.
func (c *Client) Status() *Status {
	return &Status{c}
}

// LeaderWithQueryOptions returns the address of the known leader. It sends
// the query options q with the request.
func (s *Status) LeaderWithQueryOptions(q *QueryOptions) (string, error) {
	leader, _, err := queryValue[string](q.Context(), s.c, "/v1/status/leader", nil, q)
	return leader, err
}

// Leader returns the address of the known leader.
func (s *Status) Leader() (string, error) {
	return s.LeaderWithQueryOptions(nil)
}

// PeersWithQueryOptions returns the addresses of the known Raft peers. It
// sends the query options q with the request.
func (s *Status) PeersWithQueryOptions(q *QueryOptions) ([]string, error) {
	peers, _, err := queryValue[[]string](q.Context(), s.c, "/v1/status/peers", nil, q)
	return peers, err
}

// Peers returns the addresses of the known Raft peers.
func (s *Status) Peers() ([]string, error) {
	return s.PeersWithQueryOptions(nil)
}
