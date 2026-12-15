// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// nodeMetadataNamespace is the key of the namespace in the metadata of an
// Envoy node. The bootstrap of `miso connect envoy` sets it.
const nodeMetadataNamespace = "namespace"

// parseEnterpriseMeta gives the namespace of the proxy from the metadata of
// the Envoy node. A node without a namespace is in the default namespace
// (ADR-0024).
func parseEnterpriseMeta(node *envoy_core_v3.Node) *acl.EnterpriseMeta {
	ns := node.GetMetadata().GetFields()[nodeMetadataNamespace].GetStringValue()
	entMeta := structs.NewEnterpriseMetaInDefaultPartition(acl.NormalizeNamespace(ns))
	return &entMeta
}
