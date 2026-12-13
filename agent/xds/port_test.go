// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

func TestParsePort(t *testing.T) {
	t.Parallel()

	for _, s := range []string{"1", "8080", "65535"} {
		_, err := parsePort(s)
		require.NoError(t, err, s)
	}
	for _, s := range []string{"", "0", "-1", "65536", "70000", "4294967297", "80a", " 80"} {
		_, err := parsePort(s)
		require.Error(t, err, s)
	}
}

// TestParsePort_Callers checks that the text parsers reject a port that
// does not fit in 16 bits. Before, the value wrapped in the uint32 field.
func TestParsePort_Callers(t *testing.T) {
	t.Parallel()

	_, _, _, err := parseJWTRemoteURL("https://example.com:70000/jwks")
	require.Error(t, err)

	_, err = parseCheckPath(&structs.CheckType{
		HTTP:      "http://127.0.0.1:70000/health",
		ProxyHTTP: "http://10.0.0.1:21500/health",
	})
	require.Error(t, err)

	_, err = parseCheckPath(&structs.CheckType{
		GRPC:      "127.0.0.1:8080/svc",
		ProxyGRPC: "10.0.0.1:-1/svc",
	})
	require.Error(t, err)

	p, err := parseCheckPath(&structs.CheckType{
		HTTP:      "http://127.0.0.1:8080/health",
		ProxyHTTP: "http://10.0.0.1:21500/health",
	})
	require.NoError(t, err)
	require.Equal(t, 8080, p.LocalPathPort)
	require.Equal(t, 21500, p.ListenerPort)
}
