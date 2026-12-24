// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

func namespaceTestRequest(t *testing.T, target, header string) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody)
	if header != "" {
		req.Header.Set("X-Miso-Namespace", header)
	}
	return req
}

func TestParseEntMeta_Namespace(t *testing.T) {
	t.Parallel()
	s := &HTTPHandlers{}

	cases := []struct {
		name, target, header, body, want, err string
	}{
		{name: "none", target: "/v1/kv/a", want: ""},
		{name: "query", target: "/v1/kv/a?ns=Team-A", want: "team-a"},
		{name: "header", target: "/v1/kv/a", header: "team-b", want: "team-b"},
		{name: "query before header", target: "/v1/kv/a?ns=team-a", header: "team-b", want: "team-a"},
		{name: "body before query", target: "/v1/kv/a?ns=team-a", body: "team-c", want: "team-c"},
		{name: "default", target: "/v1/kv/a?ns=Default", want: "default"},
		{name: "wildcard", target: "/v1/kv/a?ns=*", want: "*"},
		{name: "invalid", target: "/v1/kv/a?ns=bad_name", err: "invalid namespace name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta := acl.EnterpriseMeta{Namespace: tc.body}
			err := s.parseEntMeta(namespaceTestRequest(t, tc.target, tc.header), &meta)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, meta.Namespace)
		})
	}
}

func TestParseEntMetaNoWildcard_Namespace(t *testing.T) {
	t.Parallel()
	s := &HTTPHandlers{}
	var meta acl.EnterpriseMeta

	require.NoError(t, s.parseEntMetaNoWildcard(namespaceTestRequest(t, "/v1/agent/services?ns=default", ""), &meta))
	require.Equal(t, "default", meta.Namespace, "the name stays, because the token can have another namespace")
	meta = acl.EnterpriseMeta{}
	require.ErrorContains(t, s.parseEntMetaNoWildcard(namespaceTestRequest(t, "/v1/agent/services?ns=*", ""), &meta), "wildcard")
	require.NoError(t, s.parseEntMetaNoWildcard(namespaceTestRequest(t, "/v1/agent/services", "team-a"), &meta))
	require.Equal(t, "team-a", meta.Namespace)
}

func TestParseACLAuthMethodEnterpriseMeta_Namespace(t *testing.T) {
	t.Parallel()
	var meta structs.ACLAuthMethodEnterpriseMeta
	require.NoError(t, parseACLAuthMethodEnterpriseMeta(namespaceTestRequest(t, "/v1/acl/login?authmethod-ns=Team-A", ""), &meta))
	require.Equal(t, "team-a", meta.AuthMethodNamespace)
	require.NoError(t, parseACLAuthMethodEnterpriseMeta(namespaceTestRequest(t, "/v1/acl/tokens?authmethod-ns=Default", "team-a"), &meta))
	require.Equal(t, "default", meta.AuthMethodNamespace, "the name stays, because an empty value selects each namespace")
	require.ErrorContains(t, parseACLAuthMethodEnterpriseMeta(namespaceTestRequest(t, "/v1/acl/login?authmethod-ns=a_b", ""), &meta), "invalid namespace name")
}

func TestValidateEnterpriseIntentionNamespace(t *testing.T) {
	t.Parallel()
	s := &HTTPHandlers{}
	require.NoError(t, s.validateEnterpriseIntentionNamespace("SourceNS", "team-a", false))
	require.NoError(t, s.validateEnterpriseIntentionNamespace("SourceNS", "Default", false))
	require.NoError(t, s.validateEnterpriseIntentionNamespace("SourceNS", "*", true))
	require.Error(t, s.validateEnterpriseIntentionNamespace("SourceNS", "*", false))
	require.Error(t, s.validateEnterpriseIntentionNamespace("SourceNS", "bad_name", true))
}
