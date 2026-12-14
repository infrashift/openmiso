// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"io"
	"net/http"
	"strings"
	"time"
)

// License is a Consul Enterprise license.
type License struct {
	// LicenseID is the unique identifier of the license.
	LicenseID string `json:"license_id"`

	// CustomerID is the ID of the customer of the license.
	CustomerID string `json:"customer_id"`

	// InstallationID, if it has a value, locks the license to one site or
	// cluster.
	InstallationID string `json:"installation_id"`

	// IssueTime is the time of the issue of the license.
	IssueTime time.Time `json:"issue_time"`

	// StartTime is the time when the license starts to be valid.
	StartTime time.Time `json:"start_time"`

	// ExpirationTime is the time when the license expires.
	ExpirationTime time.Time `json:"expiration_time"`

	// TerminationTime is the time when the license stops all functions.
	TerminationTime time.Time `json:"termination_time"`

	// IgnoreTermination is true if the license ignores TerminationTime.
	IgnoreTermination bool `json:"ignore_termination"`

	// Product is the product of the license.
	Product string `json:"product"`

	// Flags are the flags of the license.
	Flags map[string]interface{} `json:"flags"`

	// Modules are the licensed Enterprise modules.
	Modules []string `json:"modules"`

	// Features are the features that the license enables.
	Features []string `json:"features"`
}

// LicenseReply is the response of the license endpoint.
type LicenseReply struct {
	Valid    bool
	License  *License
	Warnings []string
}

// LicenseGet returns the license of the datacenter.
func (op *Operator) LicenseGet(q *QueryOptions) (*LicenseReply, error) {
	var reply LicenseReply
	if _, err := op.c.query("/v1/operator/license", &reply, q); err != nil {
		return nil, err
	}
	return &reply, nil
}

// LicenseGetSigned returns the signed license text of the datacenter.
func (op *Operator) LicenseGetSigned(q *QueryOptions) (string, error) {
	r := op.c.newRequest(http.MethodGet, "/v1/operator/license")
	r.params.Set("signed", "1")
	r.setQueryOptions(q)
	_, resp, err := op.c.doRequest(r)
	if err != nil {
		return "", err
	}
	defer closeResponseBody(resp)
	err = requireOK(resp)
	if err != nil {
		return "", err
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// LicenseReset sets the built-in license again, if it is valid. If the
// built-in license is not valid, the current license stays.
//
// Deprecated: Consul 1.10 removed the HTTP endpoint. The agent
// configuration sets the license.
func (op *Operator) LicenseReset(opts *WriteOptions) (*LicenseReply, error) {
	reply, _, err := sendPointer[LicenseReply](opts.Context(), op.c, http.MethodDelete, "/v1/operator/license", nil, opts)
	return reply, err
}

// LicensePut sets the Consul Enterprise license of the datacenter.
//
// Deprecated: Consul 1.10 removed the HTTP endpoint. The agent
// configuration sets the license.
func (op *Operator) LicensePut(license string, opts *WriteOptions) (*LicenseReply, error) {
	var reply LicenseReply
	r := op.c.newRequest(http.MethodPut, "/v1/operator/license")
	r.setWriteOptions(opts)
	r.body = strings.NewReader(license)
	_, resp, err := op.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}

	if err := decodeBody(resp, &reply); err != nil {
		return nil, err
	}
	return &reply, nil
}
