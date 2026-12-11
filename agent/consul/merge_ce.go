// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"fmt"

	"github.com/hashicorp/serf/serf"
)

func (md *lanMergeDelegate) enterpriseNotifyMergeMember(m *serf.Member) error {
	if memberFIPS := m.Tags["fips"]; memberFIPS != "" {
		return fmt.Errorf("member '%s' is a FIPS build; OpenMiso has no FIPS build",
			m.Name)
	}
	if memberPartition := m.Tags["ap"]; memberPartition != "" {
		return fmt.Errorf("member '%s' part of partition '%s'; partitions are not supported yet",
			m.Name, memberPartition)
	}
	if segment := m.Tags["segment"]; segment != "" {
		return fmt.Errorf("member '%s' part of segment '%s'; network segments are not supported yet",
			m.Name, segment)
	}
	return nil
}
