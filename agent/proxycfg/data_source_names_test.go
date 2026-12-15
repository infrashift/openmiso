// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// recordSource is a data source that keeps its last request.
type recordSource[R any] struct{ last R }

func (s *recordSource[R]) Notify(_ context.Context, req R, _ string, _ chan<- UpdateEvent) error {
	s.last = req
	return nil
}

// TestDataSources_WithNames checks that the requests of a proxy have the
// names of their partition and namespace (ADR-0025 batch 7f).
func TestDataSources_WithNames(t *testing.T) {
	t.Parallel()
	health := new(recordSource[*structs.ServiceSpecificRequest])
	sources := DataSources{Health: health}.WithNames()
	for name, tc := range map[string]struct{ meta, want acl.EnterpriseMeta }{
		"default":   {acl.EnterpriseMeta{}, acl.EnterpriseMeta{Partition: "default", Namespace: "default"}},
		"partition": {acl.EnterpriseMeta{Partition: "p1"}, acl.EnterpriseMeta{Partition: "p1", Namespace: "default"}},
		"wildcard":  {acl.EnterpriseMeta{Namespace: "*"}, acl.EnterpriseMeta{Partition: "default", Namespace: "*"}},
	} {
		req := &structs.ServiceSpecificRequest{ServiceName: "db", EnterpriseMeta: tc.meta}
		require.NoError(t, sources.Health.Notify(t.Context(), req, "id", nil), name)
		require.Equal(t, tc.want, health.last.EnterpriseMeta, name)
		require.Equal(t, "db", health.last.ServiceName, name)
		require.Equal(t, tc.meta, req.EnterpriseMeta, "the function does not change the request of the caller")
	}
}

// TestDataSources_WithNames_AllSources checks that WithNames wraps each data
// source. The list has the data sources that need no names. Add a new data
// source to WithNames or to the list.
func TestDataSources_WithNames_AllSources(t *testing.T) {
	t.Parallel()
	noNames := map[string]string{
		"CARoots":                "no partition",
		"CompiledDiscoveryChain": "the request has the names",
		"Datacenters":            "no partition",
		"HTTPChecks":             "the local agent only",
		"LeafCertificate":        "the CSR has the names",
		"PeeringList":            "the request has the names",
		"PreparedQuery":          "no partition",
		"TrustBundle":            "the request has the names",
		"TrustBundleList":        "the request has the names",
		"DataSourcesEnterprise":  "not a data source",
	}
	sources := reflect.ValueOf(DataSources{}.WithNames())
	for i := range sources.NumField() {
		name := sources.Type().Field(i).Name
		_, skip := noNames[name]
		require.NotEqual(t, skip, !sources.Field(i).IsZero(), name)
	}
}
