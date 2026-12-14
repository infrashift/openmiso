// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Only Consul Enterprise has the /v1/operator/audit-hash endpoint. It uses
// the audit log of Consul Enterprise.

package api

import "net/http"

// AuditHashRequest is the request of AuditHash.
type AuditHashRequest struct {
	Input string
}

// AuditHashResponse is the response of AuditHash.
type AuditHashResponse struct {
	Hash string
}

// AuditHash returns the audit log hash of a.Input.
func (op *Operator) AuditHash(a *AuditHashRequest, q *QueryOptions) (*AuditHashResponse, error) {
	r := op.c.newRequest(http.MethodPost, "/v1/operator/audit-hash")
	r.setQueryOptions(q)
	r.obj = a
	_, resp, err := op.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}

	var out AuditHashResponse
	if err := decodeBody(resp, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
