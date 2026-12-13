// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/agent/structs"
)

// The enterprise parts of the usage data. TODO(ADR-0013): Phase 7 adds the
// counts for each namespace and partition.
type (
	// EnterpriseServiceUsage is the enterprise part of the service usage.
	EnterpriseServiceUsage struct{}
	// EnterpriseNodeUsage is the enterprise part of the node usage.
	EnterpriseNodeUsage struct{}
	// EnterprisePeeringUsage is the enterprise part of the peering usage.
	EnterprisePeeringUsage struct{}
	// EnterpriseKVUsage is the enterprise part of the KV usage.
	EnterpriseKVUsage struct{}
	// EnterpriseConfigEntryUsage is the enterprise part of the config entry
	// usage.
	EnterpriseConfigEntryUsage struct{}
)

func addEnterpriseNodeUsage(map[string]int, memdb.Change) {}

func addEnterprisePeeringUsage(map[string]int, memdb.Change) {}

func addEnterpriseServiceInstanceUsage(map[string]int, memdb.Change) {}

func addEnterpriseServiceUsage(map[string]int, map[structs.ServiceName]uniqueServiceState) {}

func addEnterpriseConnectServiceInstanceUsage(map[string]int, *structs.ServiceNode, int) {}

func addEnterpriseBillableServiceInstanceUsage(map[string]int, *structs.ServiceNode, int) {}

func addEnterpriseKVUsage(map[string]int, memdb.Change) {}

func addEnterpriseConfigEntryUsage(map[string]int, memdb.Change) {}

func compileEnterpriseServiceUsage(_ memdb.WatchSet, _ ReadTxn, usage structs.ServiceUsage) (structs.ServiceUsage, error) {
	return usage, nil
}

func compileEnterpriseNodeUsage(_ ReadTxn, usage NodeUsage) (NodeUsage, error) {
	return usage, nil
}

func compileEnterprisePeeringUsage(_ ReadTxn, usage PeeringUsage) (PeeringUsage, error) {
	return usage, nil
}

func compileEnterpriseKVUsage(_ ReadTxn, usage KVUsage) (KVUsage, error) {
	return usage, nil
}

func compileEnterpriseConfigEntryUsage(_ ReadTxn, usage ConfigEntryUsage) (ConfigEntryUsage, error) {
	return usage, nil
}
