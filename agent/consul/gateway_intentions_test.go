// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// TestInternal_GatewayIntentions_ConfigEntries checks the intentions of
// service-intentions config entries, which have no ID. It also checks a
// gateway in another partition and another namespace.
func TestInternal_GatewayIntentions_ConfigEntries(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	f := newIsolationFixture(t)
	_, err := testPartitionApply(f.codec, f.root, structs.PartitionOpUpsert, &structs.Partition{Name: "p1"})
	require.NoError(t, err)

	query := func(match *structs.IntentionQueryMatch) ([]string, error) {
		args := structs.IntentionQueryRequest{Datacenter: "dc1", Match: match, QueryOptions: structs.QueryOptions{Token: f.root}}
		var out structs.IndexedIntentions
		callErr := f.call("Internal.GatewayIntentions", &args, &out)
		found := make([]string, 0, len(out.Intentions))
		for _, ixn := range out.Intentions {
			found = append(found, ixn.SourceName+" to "+ixn.DestinationName)
		}
		return found, callErr
	}
	for name, entMeta := range map[string]acl.EnterpriseMeta{
		"default":   {},
		"partition": {Partition: "p1"},
		"namespace": {Namespace: "team-a"},
	} {
		t.Run(name, func(t *testing.T) {
			apply := func(entry structs.ConfigEntry) {
				t.Helper()
				var ok bool
				require.NoError(t, f.call("ConfigEntry.Apply", &structs.ConfigEntryRequest{
					Datacenter: "dc1", Op: structs.ConfigEntryUpsert, Entry: entry, WriteRequest: structs.WriteRequest{Token: f.root},
				}, &ok))
			}
			apply(&structs.TerminatingGatewayConfigEntry{
				Kind: structs.TerminatingGateway, Name: "gateway", EnterpriseMeta: entMeta,
				Services: []structs.LinkedService{{Name: "postgres", EnterpriseMeta: entMeta}, {Name: "redis", EnterpriseMeta: entMeta}},
			})
			for destination, sources := range map[string][]string{"postgres": {"api", "web"}, "redis": {"api"}, "*": {"admin"}} {
				entry := &structs.ServiceIntentionsConfigEntry{Kind: structs.ServiceIntentions, Name: destination, EnterpriseMeta: entMeta}
				for _, source := range sources {
					entry.Sources = append(entry.Sources, &structs.SourceIntention{Name: source, Action: structs.IntentionActionAllow})
				}
				apply(entry)
			}
			found, queryErr := query(&structs.IntentionQueryMatch{
				Type: structs.IntentionMatchDestination,
				Entries: []structs.IntentionMatchEntry{
					{Partition: entMeta.PartitionOrDefault(), Namespace: entMeta.NamespaceOrDefault(), Name: "gateway"},
				},
			})
			require.NoError(t, queryErr)
			require.ElementsMatch(t, []string{"api to postgres", "web to postgres", "api to redis", "admin to *"}, found)
		})
	}

	for _, match := range []*structs.IntentionQueryMatch{nil, {Type: structs.IntentionMatchDestination}} {
		_, err = query(match)
		require.ErrorContains(t, err, "expected 1 gateway name")
	}
}
