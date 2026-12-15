// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib"
)

// partitionPathPrefix is the path of one partition (ADR-0025).
const partitionPathPrefix = "/v1/partition/"

// PartitionCreate is the handler of PUT /v1/partition. The body has the
// definition and its name.
func (s *HTTPHandlers) PartitionCreate(resp http.ResponseWriter, req *http.Request) (interface{}, error) {
	return s.partitionWrite(resp, req, "")
}

// PartitionCRUD is the handler of /v1/partition/<name>. GET reads, PUT
// changes and DELETE marks the partition for delete.
func (s *HTTPHandlers) PartitionCRUD(resp http.ResponseWriter, req *http.Request) (interface{}, error) {
	name, err := url.PathUnescape(strings.TrimPrefix(req.URL.Path, partitionPathPrefix))
	if err != nil {
		return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: fmt.Sprintf("Invalid partition name: %v", err)}
	}
	if name == "" {
		return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: "Missing partition name"}
	}
	switch req.Method {
	case http.MethodGet:
		return s.partitionRead(resp, req, name)
	case http.MethodPut:
		return s.partitionWrite(resp, req, name)
	case http.MethodDelete:
		return s.partitionDelete(req, name)
	default:
		return nil, MethodNotAllowedError{req.Method, []string{http.MethodGet, http.MethodPut, http.MethodDelete}}
	}
}

// partitionRead gives the partition name, or the status 404.
func (s *HTTPHandlers) partitionRead(resp http.ResponseWriter, req *http.Request, name string) (interface{}, error) {
	args := structs.PartitionReadRequest{Datacenter: s.agent.config.Datacenter, Name: name}
	if done := s.parse(resp, req, &args.Datacenter, &args.QueryOptions); done {
		return nil, nil
	}
	var out structs.PartitionResponse
	rpcErr := s.agent.RPC(req.Context(), "Partition.Read", &args, &out)
	if err := setMeta(resp, &out.QueryMeta); err != nil {
		return nil, err
	}
	if rpcErr != nil {
		return nil, rpcErr
	}
	if out.Partition == nil {
		return nil, HTTPError{StatusCode: http.StatusNotFound, Reason: fmt.Sprintf("Partition %q does not exist", name)}
	}
	return out.Partition, nil
}

// partitionWrite adds or changes a partition. pathName is "" for a create.
// Else the name in the body must be empty or the same as pathName.
func (s *HTTPHandlers) partitionWrite(_ http.ResponseWriter, req *http.Request, pathName string) (interface{}, error) {
	args := structs.PartitionApplyRequest{Datacenter: s.agent.config.Datacenter, Op: structs.PartitionOpUpsert}
	s.parseDC(req, &args.Datacenter)
	s.parseToken(req, &args.Token)
	if err := lib.DecodeJSON(req.Body, &args.Partition); err != nil {
		return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: fmt.Sprintf("Partition decoding failed: %v", err)}
	}
	if pathName != "" {
		if args.Partition.Name != "" && !strings.EqualFold(args.Partition.Name, pathName) {
			return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: "Partition name in URL and payload do not match"}
		}
		args.Partition.Name = pathName
	}
	if args.Partition.Name == "" {
		return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: "Missing partition name"}
	}
	args.Partition.DeletedAt = nil

	var out structs.Partition
	if err := s.agent.RPC(req.Context(), "Partition.Apply", &args, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// partitionDelete marks the partition name for delete. The leader then
// deletes its data and the partition.
func (s *HTTPHandlers) partitionDelete(req *http.Request, name string) (interface{}, error) {
	args := structs.PartitionApplyRequest{
		Datacenter: s.agent.config.Datacenter,
		Op:         structs.PartitionOpDelete,
		Partition:  structs.Partition{Name: name},
	}
	s.parseDC(req, &args.Datacenter)
	s.parseToken(req, &args.Token)
	var out structs.Partition
	if err := s.agent.RPC(req.Context(), "Partition.Apply", &args, &out); err != nil {
		return nil, err
	}
	return true, nil
}

// PartitionList is the handler of GET /v1/partitions. It gives the
// partitions that the token can read.
func (s *HTTPHandlers) PartitionList(resp http.ResponseWriter, req *http.Request) (interface{}, error) {
	args := structs.DCSpecificRequest{Datacenter: s.agent.config.Datacenter}
	if done := s.parse(resp, req, &args.Datacenter, &args.QueryOptions); done {
		return nil, nil
	}
	var out structs.PartitionListResponse
	rpcErr := s.agent.RPC(req.Context(), "Partition.List", &args, &out)
	if err := setMeta(resp, &out.QueryMeta); err != nil {
		return nil, err
	}
	if rpcErr != nil {
		return nil, rpcErr
	}
	if out.Partitions == nil {
		out.Partitions = make([]*structs.Partition, 0)
	}
	return out.Partitions, nil
}
