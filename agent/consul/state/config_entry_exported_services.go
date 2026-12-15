// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-memdb"
	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/configentry"
	"github.com/infrashift/openmiso/agent/structs"
)

// SimplifiedExportedServices is an exported-services config entry without
// sameness groups. Each sameness group becomes the partitions and the peers
// of the group.
type SimplifiedExportedServices structs.ExportedServicesConfigEntry

// ServiceExportedToPartition reports whether the partition exports the
// service in the namespace ns to the partition consumer (ADR-0025).
func (s *Store) ServiceExportedToPartition(partition, ns, service, consumer string) (bool, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	_, exports, err := partitionExportsTxn(tx, nil, partition)
	if err != nil {
		return false, err
	}
	return exportedToPartition(exports, service, ns, consumer), nil
}

// NodeExportedToPartition reports whether the node in the partition has an
// instance of a service that the partition exports to the partition
// consumer. An instance that comes from a peer does not count (ADR-0025).
func (s *Store) NodeExportedToPartition(partition, node, consumer string) (bool, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	_, exports, err := partitionExportsTxn(tx, nil, partition)
	if err != nil || len(exports) == 0 {
		return false, err
	}
	allNamespaces := acl.NewEnterpriseMetaWithPartition(partition, acl.WildcardName)
	services, err := catalogServiceListByNode(tx, node, &allNamespaces, "", true)
	if err != nil {
		return false, fmt.Errorf("failed querying services for node %q: %w", node, err)
	}
	for raw := services.Next(); raw != nil; raw = services.Next() {
		svc := asType[*structs.ServiceNode](raw)
		if exportedToPartition(exports, svc.ServiceName, svc.NamespaceOrDefault(), consumer) {
			return true, nil
		}
	}
	return false, nil
}

// partitionExportsTxn gives the services that the partition exports.
func partitionExportsTxn(tx ReadTxn, ws memdb.WatchSet, partition string) (uint64, []structs.ExportedService, error) {
	entMeta := structs.DefaultEnterpriseMetaInPartition(partition)
	idx, exports, err := getSimplifiedExportedServices(tx, ws, nil, *entMeta)
	if err != nil || exports == nil {
		return idx, nil, err
	}
	return idx, exports.Services, nil
}

// exportedToPartition reports whether the exports give the service to the
// partition consumer. The name of a sidecar proxy uses the export of its
// service. As with the peers, an exact export has precedence over a wildcard
// and the service of the servers is never exported.
func exportedToPartition(exports []structs.ExportedService, service, ns, consumer string) bool {
	service = strings.TrimSuffix(service, structs.SidecarProxySuffix)
	if service == structs.ConsulServiceName {
		return false
	}
	idx := exportForService(exports, service, ns)
	if idx < 0 {
		return false
	}
	for _, c := range exports[idx].Consumers {
		if c.Partition != "" && acl.EqualPartitions(c.Partition, consumer) {
			return true
		}
	}
	return false
}

// getExportedServicesConfigEntryTxn gives the exported-services config entry
// of a partition.
//
// When overrides has the key of the entry, the function gives the value of
// overrides, also nil, and the index 0.
func getExportedServicesConfigEntryTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (uint64, *structs.ExportedServicesConfigEntry, error) {
	idx, entry, err := configEntryWithOverridesTxn(tx, ws, structs.ExportedServices, entMeta.PartitionOrDefault(), overrides, entMeta)
	if err != nil {
		return 0, nil, err
	} else if entry == nil {
		return idx, nil, nil
	}

	export, ok := entry.(*structs.ExportedServicesConfigEntry)
	if !ok {
		return 0, nil, fmt.Errorf("invalid service config type %T", entry)
	}
	return idx, export, nil
}
