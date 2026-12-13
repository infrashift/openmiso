// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"fmt"

	"github.com/infrashift/openmiso/agent/structs"
)

// CustomizeClusterName adds the CustomizationHash of the chain to the
// cluster name, if the chain has one.
func CustomizeClusterName(clusterName string, chain *structs.CompiledDiscoveryChain) string {
	if chain == nil || chain.CustomizationHash == "" {
		return clusterName
	}
	// Use a colon after this prefix, not a dot. Then the name cannot
	// be the same as the name of a subset.
	return fmt.Sprintf("%s~%s", chain.CustomizationHash, clusterName)
}
