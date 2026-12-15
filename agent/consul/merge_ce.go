// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"fmt"

	"github.com/hashicorp/serf/serf"

	"github.com/infrashift/openmiso/acl"
)

func (md *lanMergeDelegate) enterpriseNotifyMergeMember(m *serf.Member) error {
	if memberFIPS := m.Tags["fips"]; memberFIPS != "" {
		return fmt.Errorf("member '%s' is a FIPS build; OpenMiso has no FIPS build",
			m.Name)
	}
	if memberPartition := m.Tags["ap"]; !acl.EqualPartitions(memberPartition, md.partition) {
		return fmt.Errorf("member '%s' is in the partition '%s'; this gossip pool is for the partition '%s'",
			m.Name, acl.PartitionOrDefault(memberPartition), acl.PartitionOrDefault(md.partition))
	}
	if segment := m.Tags["segment"]; segment != "" {
		return fmt.Errorf("member '%s' part of segment '%s'; network segments are not supported yet",
			m.Name, segment)
	}
	return nil
}
