// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// parseEntMeta sets the namespace of entMeta from the request (ADR-0024).
// The query parameter "ns" comes first, then the header X-Miso-Namespace.
// A namespace in the body comes before both, so parseEntMeta does not
// change a namespace that entMeta already has. When the request has no
// namespace, the server uses the namespace of the token, or default.
func (s *HTTPHandlers) parseEntMeta(req *http.Request, entMeta *acl.EnterpriseMeta) error {
	ns, err := requestNamespace(req, true)
	if err != nil {
		return err
	}
	if entMeta != nil && entMeta.Namespace == "" {
		entMeta.Namespace = ns
	}
	return s.parseEntMetaPartition(req, entMeta)
}

// requestNamespace gives the lowercase namespace of the query parameter "ns"
// or of the header X-Miso-Namespace, or "". The name "default" stays, because
// a server gives an empty namespace the namespace of the token. The function
// refuses an invalid name, and the wildcard when wildcardOK is false.
func requestNamespace(req *http.Request, wildcardOK bool) (string, error) {
	source, ns := "query parameter \"ns\"", req.URL.Query().Get("ns")
	if ns == "" {
		source, ns = "header \"X-Miso-Namespace\"", req.Header.Get("X-Miso-Namespace")
	}
	if ns == "" {
		return "", nil
	}
	ns = strings.ToLower(ns)
	if ns == acl.WildcardName {
		if wildcardOK {
			return ns, nil
		}
		return "", HTTPError{StatusCode: http.StatusBadRequest, Reason: "Invalid " + source + ": this endpoint does not accept the wildcard namespace"}
	}
	if err := acl.ValidateNamespaceName(ns); err != nil {
		return "", HTTPError{StatusCode: http.StatusBadRequest, Reason: fmt.Sprintf("Invalid %s: %v", source, err)}
	}
	return ns, nil
}

func (s *HTTPHandlers) validateEnterpriseIntentionPartition(logName, partition string) error {
	if partition == "" {
		return nil
	} else if strings.ToLower(partition) == "default" {
		return nil
	}

	// Only the legacy endpoints call this function (ADR-0025).
	return HTTPError{
		StatusCode: http.StatusBadRequest,
		Reason:     "Invalid " + logName + "(" + partition + ")" + ": an intention with an ID can only be in the default partition",
	}
}

// validateEnterpriseIntentionNamespace refuses an invalid namespace name in
// an intention, and the wildcard when wildcardOK is false.
func (s *HTTPHandlers) validateEnterpriseIntentionNamespace(logName, ns string, wildcardOK bool) error {
	if err := structs.ValidateIntentionNamespace(ns, wildcardOK); err != nil {
		return HTTPError{StatusCode: http.StatusBadRequest, Reason: "Invalid " + logName + "(" + ns + "): " + err.Error()}
	}
	return nil
}

// parseEntMetaNoWildcard is parseEntMeta without the wildcard namespace and
// the wildcard partition.
// The endpoints of the local agent use it, because each local service and
// check is in one namespace (ADR-0024).
func (s *HTTPHandlers) parseEntMetaNoWildcard(req *http.Request, entMeta *acl.EnterpriseMeta) error {
	if _, err := requestNamespace(req, false); err != nil {
		return err
	}
	if _, err := requestPartition(req, false); err != nil {
		return err
	}
	return s.parseEntMeta(req, entMeta)
}

// rewordUnknownEnterpriseFieldError gives err. The bodies accept the
// field Namespace since ADR-0024, so no field needs other words.
func (s *HTTPHandlers) rewordUnknownEnterpriseFieldError(err error) error {
	return err
}

// parseACLAuthMethodEnterpriseMeta sets the namespace of the auth method
// from the query parameter "authmethod-ns". The name "default" stays, because
// an empty value selects the auth methods of each namespace (ADR-0024).
func parseACLAuthMethodEnterpriseMeta(req *http.Request, meta *structs.ACLAuthMethodEnterpriseMeta) error {
	methodNS := strings.ToLower(req.URL.Query().Get("authmethod-ns"))
	if methodNS == "" {
		return nil
	}
	if err := acl.ValidateNamespaceName(methodNS); err != nil {
		return HTTPError{StatusCode: http.StatusBadRequest, Reason: fmt.Sprintf("Invalid query parameter \"authmethod-ns\": %v", err)}
	}
	if meta != nil {
		meta.AuthMethodNamespace = methodNS
	}
	return nil
}

// enterpriseHandler adds the audit log when the configuration has one
// (ADR-0026).
func (s *HTTPHandlers) enterpriseHandler(next http.Handler) http.Handler {
	if s.agent.auditLog == nil {
		return next
	}
	return s.withAudit(next)
}

// parseEntMetaPartition sets the partition of meta from the request
// (ADR-0025). The query parameter "partition" comes first, then the header
// X-Miso-Partition. A partition in the body comes before both, so
// parseEntMetaPartition does not change a partition that meta already has.
// When the request has no partition, the server uses the partition of the
// token, or default. The server refuses a partition that does not exist.
func (s *HTTPHandlers) parseEntMetaPartition(req *http.Request, meta *acl.EnterpriseMeta) error {
	partition, err := requestPartition(req, true)
	if err != nil {
		return err
	}
	if meta != nil && meta.Partition == "" {
		meta.Partition = partition
	}
	return nil
}

// requestPartition gives the lowercase partition of the query parameter
// "partition" or of the header X-Miso-Partition, or "". The name "default"
// stays, because a server gives an empty partition the partition of the
// token. The function refuses an invalid name, and the wildcard when
// wildcardOK is false.
func requestPartition(req *http.Request, wildcardOK bool) (string, error) {
	source, partition := "query parameter \"partition\"", req.URL.Query().Get("partition")
	if partition == "" {
		source, partition = "header \"X-Miso-Partition\"", req.Header.Get("X-Miso-Partition")
	}
	if partition == "" {
		return "", nil
	}
	partition = strings.ToLower(partition)
	if partition == acl.WildcardPartitionName {
		if wildcardOK {
			return partition, nil
		}
		return "", HTTPError{StatusCode: http.StatusBadRequest, Reason: "Invalid " + source + ": this endpoint does not accept the wildcard partition"}
	}
	if err := acl.ValidatePartitionName(partition); err != nil {
		return "", HTTPError{StatusCode: http.StatusBadRequest, Reason: fmt.Sprintf("Invalid %s: %v", source, err)}
	}
	return partition, nil
}

// agentGossipEnterpriseMeta gives the partition of a request to the gossip
// endpoints of the agent: the partition of the request, else the partition
// of the agent. The gossip endpoints do not accept the wildcard partition.
func (s *HTTPHandlers) agentGossipEnterpriseMeta(req *http.Request) (*acl.EnterpriseMeta, error) {
	partition, err := requestPartition(req, false)
	if err != nil {
		return nil, err
	}
	if partition == "" {
		return s.agent.AgentEnterpriseMeta(), nil
	}
	meta := acl.NewEnterpriseMetaWithPartition(partition, "")
	return &meta, nil
}

// isTenancyNotFound tells if err is a request for a partition or a namespace
// that does not exist. That is a client error (ADR-0024, ADR-0025). The text of
// the error crosses the RPC layer, but its type does not.
func isTenancyNotFound(err error) bool {
	for _, target := range [...]error{acl.ErrPartitionNotFound, acl.ErrNamespaceNotFound} {
		if errors.Is(err, target) || strings.Contains(err.Error(), target.Error()) {
			return true
		}
	}
	return false
}
