// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"io"
	"net/http"
)

// Snapshot gives access to the `/v1/snapshot` endpoint. Use it to take
// snapshots of the internal state of the cluster, and to restore snapshots
// after a disaster.
type Snapshot struct {
	c *Client
}

// Snapshot returns a handle that exposes the snapshot endpoints.
func (c *Client) Snapshot() *Snapshot {
	return &Snapshot{c}
}

// Save requests a new snapshot and gives an `io.ReadCloser` with the snapshot
// data to save. If Save does not return an error, the caller must close the
// `io.ReadCloser`. Save uses only these query options: `Datacenter`,
// `AllowStale` and `Token`.
func (s *Snapshot) Save(q *QueryOptions) (io.ReadCloser, *QueryMeta, error) {
	r := s.c.newRequest(http.MethodGet, "/v1/snapshot")
	r.setQueryOptions(q)

	rtt, resp, err := s.c.doRequestContext(q.Context(), r)
	if err != nil {
		return nil, nil, err
	}
	if err := requireOK(resp); err != nil {
		return nil, nil, err
	}

	qm := &QueryMeta{}
	parseQueryMeta(resp, qm)
	qm.RequestTime = rtt
	return resp.Body, qm, nil
}

// Restore sends the snapshot data in to the agent, and the agent restores
// the snapshot.
func (s *Snapshot) Restore(q *WriteOptions, in io.Reader) error {
	r := s.c.newRequest(http.MethodPut, "/v1/snapshot")
	r.body = in
	r.header.Set("Content-Type", "application/octet-stream")
	r.setWriteOptions(q)
	_, resp, err := s.c.doRequestContext(q.Context(), r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	return requireOK(resp)
}
