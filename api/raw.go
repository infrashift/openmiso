// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

// Raw sends raw queries to custom endpoints.
type Raw struct {
	c *Client
}

// Raw returns a handle to the raw query endpoints.
func (c *Client) Raw() *Raw {
	return &Raw{c}
}

// Query sends a GET request to endpoint and decodes the response into out
// with the standard Consul conventions.
func (raw *Raw) Query(endpoint string, out interface{}, q *QueryOptions) (*QueryMeta, error) {
	return raw.c.query(endpoint, out, q)
}

// Write sends a PUT request with the body in to endpoint and decodes the
// response into out with the standard Consul conventions.
func (raw *Raw) Write(endpoint string, in, out interface{}, q *WriteOptions) (*WriteMeta, error) {
	return raw.c.write(endpoint, in, out, q)
}
