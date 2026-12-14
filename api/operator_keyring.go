// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

// keyringRequest is the body of a keyring operation.
type keyringRequest struct {
	Key string
}

// KeyringResponse is the result of a list of the gossip encryption keys.
type KeyringResponse struct {
	// WAN is true if the response is for a WAN ring.
	WAN bool

	// Datacenter is the name of the datacenter of the response.
	Datacenter string

	// Segment is the network segment of the response.
	Segment string

	// Partition is the admin partition of the response.
	Partition string `json:",omitempty"`

	// Messages has the information and the errors from Serf.
	Messages map[string]string `json:",omitempty"`

	// Keys maps each encryption key to the number of nodes that have it.
	Keys map[string]int

	// PrimaryKeys maps each primary encryption key to the number of nodes
	// that use it.
	PrimaryKeys map[string]int

	// NumNodes is the total number of nodes in the ring.
	NumNodes int
}

// KeyringInstall adds a new gossip encryption key to the cluster.
func (op *Operator) KeyringInstall(key string, q *WriteOptions) error {
	r := op.c.newRequest("POST", "/v1/operator/keyring")
	r.setWriteOptions(q)
	r.obj = keyringRequest{
		Key: key,
	}
	_, resp, err := op.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// KeyringList returns the gossip encryption keys of the cluster.
func (op *Operator) KeyringList(q *QueryOptions) ([]*KeyringResponse, error) {
	r := op.c.newRequest("GET", "/v1/operator/keyring")
	r.setQueryOptions(q)
	_, resp, err := op.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}

	var out []*KeyringResponse
	if err := decodeBody(resp, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// KeyringRemove removes a gossip encryption key from the cluster.
func (op *Operator) KeyringRemove(key string, q *WriteOptions) error {
	r := op.c.newRequest("DELETE", "/v1/operator/keyring")
	r.setWriteOptions(q)
	r.obj = keyringRequest{
		Key: key,
	}
	_, resp, err := op.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// KeyringUse changes the active gossip encryption key.
func (op *Operator) KeyringUse(key string, q *WriteOptions) error {
	r := op.c.newRequest("PUT", "/v1/operator/keyring")
	r.setWriteOptions(q)
	r.obj = keyringRequest{
		Key: key,
	}
	_, resp, err := op.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}
