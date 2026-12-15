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

// namespacePathPrefix is the path of one namespace (ADR-0024).
const namespacePathPrefix = "/v1/namespace/"

// NamespaceCreate is the handler of PUT /v1/namespace. The body has the
// definition and its name.
func (s *HTTPHandlers) NamespaceCreate(resp http.ResponseWriter, req *http.Request) (interface{}, error) {
	return s.namespaceWrite(resp, req, "")
}

// NamespaceCRUD is the handler of /v1/namespace/<name>. GET reads, PUT
// changes and DELETE marks the namespace for delete.
func (s *HTTPHandlers) NamespaceCRUD(resp http.ResponseWriter, req *http.Request) (interface{}, error) {
	name, err := url.PathUnescape(strings.TrimPrefix(req.URL.Path, namespacePathPrefix))
	if err != nil {
		return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: fmt.Sprintf("Invalid namespace name: %v", err)}
	}
	if name == "" {
		return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: "Missing namespace name"}
	}
	switch req.Method {
	case http.MethodGet:
		return s.namespaceRead(resp, req, name)
	case http.MethodPut:
		return s.namespaceWrite(resp, req, name)
	case http.MethodDelete:
		return s.namespaceDelete(req, name)
	default:
		return nil, MethodNotAllowedError{req.Method, []string{http.MethodGet, http.MethodPut, http.MethodDelete}}
	}
}

// namespaceRead gives the namespace name, or the status 404.
func (s *HTTPHandlers) namespaceRead(resp http.ResponseWriter, req *http.Request, name string) (interface{}, error) {
	args := structs.NamespaceSpecificRequest{Datacenter: s.agent.config.Datacenter, Name: name}
	if done := s.parse(resp, req, &args.Datacenter, &args.QueryOptions); done {
		return nil, nil
	}
	var out structs.NamespaceResponse
	rpcErr := s.agent.RPC(req.Context(), "Namespace.Read", &args, &out)
	if err := setMeta(resp, &out.QueryMeta); err != nil {
		return nil, err
	}
	if rpcErr != nil {
		return nil, rpcErr
	}
	if out.Namespace == nil {
		return nil, HTTPError{StatusCode: http.StatusNotFound, Reason: fmt.Sprintf("Namespace %q does not exist", name)}
	}
	return out.Namespace, nil
}

// namespaceWrite adds or changes a namespace. pathName is "" for a create.
// Else the name in the body must be empty or the same as pathName.
func (s *HTTPHandlers) namespaceWrite(_ http.ResponseWriter, req *http.Request, pathName string) (interface{}, error) {
	args := structs.NamespaceApplyRequest{Datacenter: s.agent.config.Datacenter, Op: structs.NamespaceOpUpsert}
	s.parseDC(req, &args.Datacenter)
	s.parseToken(req, &args.Token)
	if err := lib.DecodeJSON(req.Body, &args.Namespace); err != nil {
		return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: fmt.Sprintf("Namespace decoding failed: %v", err)}
	}
	if pathName != "" {
		if args.Namespace.Name != "" && !strings.EqualFold(args.Namespace.Name, pathName) {
			return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: "Namespace name in URL and payload do not match"}
		}
		args.Namespace.Name = pathName
	}
	if args.Namespace.Name == "" {
		return nil, HTTPError{StatusCode: http.StatusBadRequest, Reason: "Missing namespace name"}
	}
	args.Namespace.DeletedAt = nil

	var out structs.Namespace
	if err := s.agent.RPC(req.Context(), "Namespace.Apply", &args, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// namespaceDelete marks the namespace name for delete. The leader then
// deletes its data and the namespace.
func (s *HTTPHandlers) namespaceDelete(req *http.Request, name string) (interface{}, error) {
	args := structs.NamespaceApplyRequest{
		Datacenter: s.agent.config.Datacenter,
		Op:         structs.NamespaceOpDelete,
		Namespace:  structs.Namespace{Name: name},
	}
	s.parseDC(req, &args.Datacenter)
	s.parseToken(req, &args.Token)
	var out structs.Namespace
	if err := s.agent.RPC(req.Context(), "Namespace.Apply", &args, &out); err != nil {
		return nil, err
	}
	return true, nil
}

// NamespaceList is the handler of GET /v1/namespaces. It gives the
// namespaces that the token can read.
func (s *HTTPHandlers) NamespaceList(resp http.ResponseWriter, req *http.Request) (interface{}, error) {
	args := structs.DCSpecificRequest{Datacenter: s.agent.config.Datacenter}
	if done := s.parse(resp, req, &args.Datacenter, &args.QueryOptions); done {
		return nil, nil
	}
	var out structs.NamespaceListResponse
	rpcErr := s.agent.RPC(req.Context(), "Namespace.List", &args, &out)
	if err := setMeta(resp, &out.QueryMeta); err != nil {
		return nil, err
	}
	if rpcErr != nil {
		return nil, rpcErr
	}
	if out.Namespaces == nil {
		out.Namespaces = make([]*structs.Namespace, 0)
	}
	return out.Namespaces, nil
}
