// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"

	"github.com/infrashift/openmiso/acl"
)

// The keys of the namespace and the partition in the metadata of an Envoy
// node. The bootstrap of `miso connect envoy` sets them.
const (
	nodeMetadataNamespace = "namespace"
	nodeMetadataPartition = "partition"
)

// parseEnterpriseMeta gives the partition and the namespace of the proxy from
// the metadata of the Envoy node. A node without a value uses the default
// value (ADR-0024, ADR-0025).
func parseEnterpriseMeta(node *envoy_core_v3.Node) *acl.EnterpriseMeta {
	fields := node.GetMetadata().GetFields()
	ns := fields[nodeMetadataNamespace].GetStringValue()
	partition := fields[nodeMetadataPartition].GetStringValue()
	entMeta := acl.NewEnterpriseMetaWithPartition(acl.NormalizePartition(partition), acl.NormalizeNamespace(ns))
	return &entMeta
}
