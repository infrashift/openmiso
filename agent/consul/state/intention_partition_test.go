// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// partitionIntentions gives a store with the partitions p1 and p2. In p1,
// the intentions of db allow web of p1, api of default and job of p2. In
// default, the intentions of db allow cron.
func partitionIntentions(t *testing.T) *Store {
	t.Helper()
	s := testStateStore(t)
	for i, name := range []string{"p1", "p2"} {
		require.NoError(t, s.PartitionSet(uint64(i+1), &structs.Partition{Name: name}))
	}
	source := func(name, partition string) *structs.SourceIntention {
		src := &structs.SourceIntention{Name: name, Action: structs.IntentionActionAllow}
		src.Partition = partition
		return src
	}
	entries := []*structs.ServiceIntentionsConfigEntry{
		{
			Kind: structs.ServiceIntentions, Name: "db",
			EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition("p1"),
			Sources:        []*structs.SourceIntention{source("web", ""), source("api", "default"), source("job", "p2")},
		},
		{Kind: structs.ServiceIntentions, Name: "db", Sources: []*structs.SourceIntention{source("cron", "")}},
	}
	for i, entry := range entries {
		// The server normalizes an entry more than one time.
		require.NoError(t, entry.Normalize())
		require.NoError(t, entry.Normalize())
		require.NoError(t, entry.Validate())
		require.NoError(t, s.EnsureConfigEntry(uint64(i+10), entry))
	}
	return s
}

// TestStore_IntentionMatch_Partition checks the partition of the source and
// the destination of an intention (ADR-0025 batch 7d-2).
func TestStore_IntentionMatch_Partition(t *testing.T) {
	t.Parallel()
	s := partitionIntentions(t)
	match := func(partition, name string, matchType structs.IntentionMatchType) []string {
		t.Helper()
		entry := structs.IntentionMatchEntry{Partition: partition, Namespace: "default", Name: name}
		_, ixns, err := s.IntentionMatchOne(nil, entry, matchType, structs.IntentionTargetService)
		require.NoError(t, err)
		out := make([]string, 0, len(ixns))
		for _, ixn := range ixns {
			src, dst := ixn.SourceServiceName(), ixn.DestinationServiceName()
			out = append(out, src.PartitionOrDefault()+"/"+src.Name+" => "+dst.PartitionOrDefault()+"/"+dst.Name)
		}
		return out
	}
	require.ElementsMatch(t, []string{"p1/web => p1/db", "default/api => p1/db", "p2/job => p1/db"},
		match("p1", "db", structs.IntentionMatchDestination))
	require.Equal(t, []string{"default/cron => default/db"}, match("default", "db", structs.IntentionMatchDestination))
	require.Empty(t, match("p2", "db", structs.IntentionMatchDestination))

	require.Equal(t, []string{"p1/web => p1/db"}, match("p1", "web", structs.IntentionMatchSource))
	require.Empty(t, match("default", "web", structs.IntentionMatchSource), "web of default is not a source")
	require.Equal(t, []string{"default/api => p1/db"}, match("default", "api", structs.IntentionMatchSource))
	require.Empty(t, match("p1", "api", structs.IntentionMatchSource))
	require.Equal(t, []string{"p2/job => p1/db"}, match("p2", "job", structs.IntentionMatchSource))
}
