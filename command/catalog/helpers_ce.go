// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package catalog

import (
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/api"
)

// NodesHeader returns the header row of the node table. The 0x1f unit
// separator divides the columns.
func NodesHeader(isDetailed bool) string {
	if isDetailed {
		return "Node\x1fID\x1fAddress\x1fDC\x1fTaggedAddresses\x1fMeta"
	}
	return "Node\x1fID\x1fAddress\x1fDC"
}

// NodeRow returns the table row of the node. The 0x1f unit separator
// divides the columns.
func NodeRow(node *api.Node, isDetailed bool) string {
	if isDetailed {
		return fmt.Sprintf("%s\x1f%s\x1f%s\x1f%s\x1f%s\x1f%s",
			node.Node, node.ID, node.Address, node.Datacenter,
			mapToKV(node.TaggedAddresses, ", "), mapToKV(node.Meta, ", "))
	}
	// In the short mode, show only the first group of the ID.
	id := node.ID
	idx := strings.Index(id, "-")
	if idx > 0 {
		id = id[0:idx]
	}
	return fmt.Sprintf("%s\x1f%s\x1f%s\x1f%s",
		node.Node, id, node.Address, node.Datacenter)
}
