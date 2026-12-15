// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/structs"
	msgpackrpc "github.com/infrashift/openmiso/internal/msgpackrpc"
	"github.com/infrashift/openmiso/testrpc"
)

// TestConnectCASign_Namespace checks that the CA checks service:write in the
// namespace of the SPIFFE ID of the CSR (ADR-0024). A token for default/web
// must not get a certificate for team-a/web.
func TestConnectCASign_Namespace(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, s1 := testServerWithConfig(t, func(c *Config) {
		c.PrimaryDatacenter = "dc1"
		c.ACLsEnabled = true
		c.ACLInitialManagementToken = "root"
		c.ACLResolverSettings.ACLDefaultPolicy = "deny"
	})
	t.Cleanup(func() { require.NoError(t, s1.Shutdown()) })
	codec := rpcClient(t, s1)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	testrpc.WaitForLeader(t, s1.RPC, "dc1")

	_, err := testNamespaceApply(codec, "root", structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a"})
	require.NoError(t, err)

	defaultToken, err := upsertTestTokenWithPolicyRules(codec, "root", "dc1", `service: web: policy: "write"`)
	require.NoError(t, err)
	teamAToken, err := upsertTestTokenWithPolicyRules(codec, "root", "dc1", `namespace: "team-a": service: web: policy: "write"`)
	require.NoError(t, err)
	defaultWeb, teamAWeb := defaultToken.SecretID, teamAToken.SecretID
	base := connect.TestSpiffeIDService(t, "web")
	inTeamA := &connect.SpiffeIDService{Host: base.Host, Namespace: "team-a", Datacenter: base.Datacenter, Service: "web"}

	sign := func(token string, id connect.CertURI) (structs.IssuedCert, error) {
		csr, _ := connect.TestCSR(t, id)
		args := &structs.CASignRequest{Datacenter: "dc1", CSR: csr, WriteRequest: structs.WriteRequest{Token: token}}
		var reply structs.IssuedCert
		callErr := msgpackrpc.CallWithCodec(codec, "ConnectCA.Sign", args, &reply)
		return reply, callErr
	}

	_, err = sign(defaultWeb, inTeamA)
	require.ErrorContains(t, err, acl.ErrPermissionDenied.Error(), "a token for default/web cannot sign team-a/web")

	_, err = sign(teamAWeb, base)
	require.ErrorContains(t, err, acl.ErrPermissionDenied.Error(), "a token for team-a/web cannot sign default/web")

	cert, err := sign(teamAWeb, inTeamA)
	require.NoError(t, err)
	require.Equal(t, "team-a", cert.NamespaceOrDefault())
	require.Contains(t, cert.ServiceURI, "/ns/team-a/")
}
