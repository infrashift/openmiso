// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/hashicorp/consul-net-rpc/net/rpc"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/structs"
	msgpackrpc "github.com/infrashift/openmiso/internal/msgpackrpc"
)

// testSign signs a CSR for the ID with the token.
func testSign(t *testing.T, codec rpc.ClientCodec, token string, id connect.CertURI) (*structs.IssuedCert, error) {
	t.Helper()
	csr, _ := connect.TestCSR(t, id)
	args := &structs.CASignRequest{Datacenter: "dc1", CSR: csr, WriteRequest: structs.WriteRequest{Token: token}}
	var reply structs.IssuedCert
	err := msgpackrpc.CallWithCodec(codec, "ConnectCA.Sign", args, &reply)
	return &reply, err
}

// TestConnectCASign_Partition checks that a token gets a certificate only
// for an identity in its own partition (ADR-0025 batch 7d-1).
func TestConnectCASign_Partition(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	codec := testPartitionServer(t)
	root := TestDefaultInitialManagementToken
	tokens := make(map[string]string)
	for _, name := range []string{"default", "p1"} {
		_, err := testPartitionApply(codec, root, structs.PartitionOpUpsert, &structs.Partition{Name: name})
		require.NoError(t, err)
		meta := acl.NewEnterpriseMetaWithPartition(name, "")
		token, err := upsertTestTokenWithPolicyRulesInEntMeta(codec, root, "dc1", `
service: web: policy: "write"
node: n1: policy: "write"
mesh: "write"`, &meta)
		require.NoError(t, err)
		tokens[name] = token.SecretID
	}

	host := connect.TestClusterID + ".miso"
	ids := map[string]func(partition string) connect.CertURI{
		"service": func(p string) connect.CertURI {
			return &connect.SpiffeIDService{Host: host, Partition: p, Namespace: "default", Datacenter: "dc1", Service: "web"}
		},
		"agent": func(p string) connect.CertURI {
			return &connect.SpiffeIDAgent{Host: host, Partition: p, Datacenter: "dc1", Agent: "n1"}
		},
		"mesh gateway": func(p string) connect.CertURI {
			return &connect.SpiffeIDMeshGateway{Host: host, Partition: p, Datacenter: "dc1"}
		},
	}
	for name, id := range ids {
		for _, partition := range []string{"default", "p1"} {
			for _, owner := range []string{"default", "p1"} {
				cert, err := testSign(t, codec, tokens[owner], id(partition))
				if owner != partition {
					require.True(t, acl.IsErrPermissionDenied(err), "%s: the token of %s signed for %s: %v", name, owner, partition, err)
					continue
				}
				require.NoError(t, err, "%s in %s", name, partition)
				require.Equal(t, partition, cert.PartitionOrDefault(), name)
			}
		}
		for _, bad := range []string{"*", "p_1"} {
			_, err := testSign(t, codec, root, id(bad))
			require.Error(t, err, "%s: partition %q is not valid", name, bad)
		}
	}
}
