// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/structs"
)

// TestIntentionSource_SpiffePattern_Partition checks that the RBAC pattern of
// an intention matches only the source in its partition (ADR-0025 batch
// 7d-2).
func TestIntentionSource_SpiffePattern_Partition(t *testing.T) {
	t.Parallel()
	ixn := structs.Intention{SourcePartition: "p1", SourceNS: "default", SourceName: "web", DestinationPartition: "p1", DestinationName: "db"}
	src := rbacService{ServiceName: ixn.SourceServiceName(), TrustDomain: "test.miso"}
	pattern := regexp.MustCompile(makeSpiffePattern(&src))
	for partition, want := range map[string]bool{"p1": true, "default": false, "p2": false} {
		id := connect.SpiffeIDService{Host: "test.miso", Partition: partition, Namespace: "default", Datacenter: "dc1", Service: "web"}
		require.Equal(t, want, pattern.MatchString(id.URI().String()), partition)
	}
}
