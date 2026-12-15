// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
)

// TestServiceIntentions_NormalizeAgain checks that a source in "default"
// stays there when the server normalizes the entry again. This is also true
// for an entry from the JSON of the API (ADR-0025 batch 7d-2).
func TestServiceIntentions_NormalizeAgain(t *testing.T) {
	t.Parallel()
	source := func(name, partition, ns string) *SourceIntention {
		return &SourceIntention{
			Name: name, Action: IntentionActionAllow,
			EnterpriseMeta: acl.EnterpriseMeta{Partition: partition, Namespace: ns},
		}
	}
	entry := &ServiceIntentionsConfigEntry{
		Kind: ServiceIntentions, Name: "db",
		EnterpriseMeta: acl.EnterpriseMeta{Partition: "p1", Namespace: "team-a"},
		Sources: []*SourceIntention{
			source("a", "", ""), source("b", "default", "default"), source("c", "Default", ""), source("d", "p2", "team-b"),
		},
	}
	want := map[string]string{"a": "p1/team-a", "b": "default/default", "c": "default/team-a", "d": "p2/team-b"}
	check := func(entry *ServiceIntentionsConfigEntry) {
		t.Helper()
		got := make(map[string]string)
		for _, src := range entry.Sources {
			sn := src.SourceServiceName()
			got[src.Name] = sn.PartitionOrDefault() + "/" + sn.NamespaceOrDefault()
		}
		require.Equal(t, want, got)
	}
	require.NoError(t, entry.Normalize())
	check(entry)
	require.NoError(t, entry.Normalize())
	check(entry)
	require.NoError(t, entry.Validate())

	raw, err := json.Marshal(entry)
	require.NoError(t, err)
	var again ServiceIntentionsConfigEntry
	require.NoError(t, json.Unmarshal(raw, &again))
	require.NoError(t, again.Normalize())
	check(&again)

	bad := &ServiceIntentionsConfigEntry{Kind: ServiceIntentions, Name: "db", Sources: []*SourceIntention{source("a", "p_1", "")}}
	require.NoError(t, bad.Normalize())
	require.ErrorContains(t, bad.Validate(), `invalid partition name "p_1"`)
}

// TestIntention_FillPartitionAndNamespace_Partitions checks the partitions
// of an intention after the defaults (ADR-0025 batch 7d-2).
func TestIntention_FillPartitionAndNamespace_Partitions(t *testing.T) {
	t.Parallel()
	p1 := acl.NewEnterpriseMetaWithPartition("p1", "")
	cases := map[string]struct {
		ixn         Intention
		meta        *acl.EnterpriseMeta
		source, dst string
	}{
		"no partition":        {Intention{}, nil, "", ""},
		"default has no name": {Intention{SourcePartition: "default", DestinationPartition: "Default"}, nil, "", ""},
		"partition of token":  {Intention{}, &p1, "p1", "p1"},
		"source in default":   {Intention{SourcePartition: "default"}, &p1, "default", "p1"},
		"destination only":    {Intention{DestinationPartition: "P2"}, nil, "default", "p2"},
		"source in a peer":    {Intention{SourcePeer: "peer1"}, &p1, "", "p1"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tc.ixn.FillPartitionAndNamespace(tc.meta, true)
			require.Equal(t, tc.source, tc.ixn.SourcePartition)
			require.Equal(t, tc.dst, tc.ixn.DestinationPartition)
		})
	}

	onClient := Intention{SourcePartition: "default"}
	onClient.FillPartitionAndNamespace(nil, false)
	require.Equal(t, "default", onClient.SourcePartition, "a client keeps the name for the server")
	require.Empty(t, onClient.DestinationPartition)
}

// TestIntention_ToConfigEntry_DefaultSource checks that the entry of an
// intention keeps a source in "default" when the destination is in another
// partition or namespace (ADR-0025 batch 7d-2).
func TestIntention_ToConfigEntry_DefaultSource(t *testing.T) {
	t.Parallel()
	for _, dst := range []acl.EnterpriseMeta{
		acl.NewEnterpriseMetaWithPartition("", ""),
		acl.NewEnterpriseMetaWithPartition("p1", ""),
		acl.NewEnterpriseMetaWithPartition("", "team-a"),
		acl.NewEnterpriseMetaWithPartition("p1", "team-a"),
	} {
		ixn := &Intention{
			SourcePartition: "default", SourceNS: "default", SourceName: "web", Action: IntentionActionAllow,
			DestinationPartition: dst.PartitionOrDefault(), DestinationNS: dst.NamespaceOrDefault(), DestinationName: "db",
		}
		entry := ixn.ToConfigEntry(false)
		require.NoError(t, entry.Normalize())
		got := entry.ToIntention(entry.Sources[0])
		require.Equal(t, NewServiceName("web", nil), got.SourceServiceName(), dst)
		require.Equal(t, NewServiceName("db", &dst), got.DestinationServiceName(), dst)
	}
}

// TestIntention_FillPartitionAndNamespace_ClientNames checks that a client
// keeps the name "default" of a request. For an empty value, the server uses
// the partition of the token (ADR-0025 batch 7f).
func TestIntention_FillPartitionAndNamespace_ClientNames(t *testing.T) {
	t.Parallel()
	var ixn Intention
	ixn.FillPartitionAndNamespace(&acl.EnterpriseMeta{Partition: "default", Namespace: "default"}, false)
	require.Equal(t, "default", ixn.SourcePartition)
	require.Equal(t, "default", ixn.DestinationPartition)
	require.Equal(t, "default", ixn.SourceNS)
	require.Equal(t, "default", ixn.DestinationNS)
}
