// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"
)

func TestExportedServicesConfigEntry_CE(t *testing.T) {
	cases := map[string]configEntryTestcase{
		"normalize: noop in ce": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name: "web",
						Consumers: []ServiceConsumer{
							{
								Peer: "bar",
							},
						},
					},
				},
			},
			expected: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name:      "web",
						Namespace: "",
						Consumers: []ServiceConsumer{
							{
								Peer: "bar",
							},
						},
					},
				},
			},
		},
		"normalize: names of partitions (ADR-0025)": {
			entry: &ExportedServicesConfigEntry{
				Name: "P1",
				Services: []ExportedService{
					{Name: "web", Consumers: []ServiceConsumer{{Partition: "P2"}, {Partition: "Default"}, {Peer: "Bar"}}},
				},
			},
			expected: &ExportedServicesConfigEntry{
				Name: "p1",
				Services: []ExportedService{
					{Name: "web", Consumers: []ServiceConsumer{{Partition: "p2"}, {Partition: "default"}, {Peer: "Bar"}}},
				},
				EnterpriseMeta: *DefaultEnterpriseMetaInPartition("p1"),
			},
		},
		"validate: empty name": {
			entry: &ExportedServicesConfigEntry{
				Name: "",
			},
			validateErr: `exported-services Name must be the name of the partition`,
		},
		"validate: wildcard name": {
			entry: &ExportedServicesConfigEntry{
				Name: WildcardSpecifier,
			},
			validateErr: `exported-services Name must be the name of the partition`,
		},
		"validate: consumer partition that is not valid": {
			entry: &ExportedServicesConfigEntry{
				Name:     "default",
				Services: []ExportedService{{Name: "web", Consumers: []ServiceConsumer{{Partition: "ap_1"}}}},
			},
			validateErr: `Services[0].Consumers[0]: invalid partition name "ap_1"`,
		},
		"validate: export to its own partition": {
			entry: &ExportedServicesConfigEntry{
				Name:     "p1",
				Services: []ExportedService{{Name: "web", Consumers: []ServiceConsumer{{Partition: "P1"}}}},
			},
			validateErr: `Services[0].Consumers[0]: a partition cannot export a service to itself`,
		},
		"validate: sameness groups are enterprise only": {
			entry: &ExportedServicesConfigEntry{
				Name: "default",
				Services: []ExportedService{
					{
						Name: "web",
						Consumers: []ServiceConsumer{
							{
								SamenessGroup: "sg",
							},
						},
					},
				},
			},
			validateErr: `Services[0].Consumers[0]: sameness-groups are an enterprise-only feature`,
		},
	}

	testConfigEntryNormalizeAndValidate(t, cases)
}
