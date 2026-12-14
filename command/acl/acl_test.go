// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"fmt"
	"io"
	"testing"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/infrashift/openmiso/testrpc"
	"github.com/stretchr/testify/require"
)

func Test_GetPolicyIDByName_Builtins(t *testing.T) {
	t.Parallel()

	a := agent.StartTestAgent(t,
		agent.TestAgent{
			LogOutput: io.Discard,
			CUE: `
				primary_datacenter: "dc1"
				acl: {
					enabled: true
					tokens: initial_management_file: "` + testutil.SecretFile(t, "root") + `"
				}
			`,
		},
	)

	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForTestAgent(t, a.RPC, "dc1", testrpc.WithToken("root"))

	client := a.Client()
	client.AddHeader("X-Miso-Token", "root")

	for _, policy := range structs.ACLBuiltinPolicies {
		name := fmt.Sprintf("%s policy", policy.Name)
		t.Run(name, func(t *testing.T) {
			id, err := GetPolicyIDByName(client, policy.Name)
			require.NoError(t, err)
			require.Equal(t, policy.ID, id)
		})
	}
}

func Test_GetPolicyIDFromPartial_Builtins(t *testing.T) {
	t.Parallel()

	a := agent.StartTestAgent(t,
		agent.TestAgent{
			LogOutput: io.Discard,
			CUE: `
				primary_datacenter: "dc1"
				acl: {
					enabled: true
					tokens: initial_management_file: "` + testutil.SecretFile(t, "root") + `"
				}
			`,
		},
	)

	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForTestAgent(t, a.RPC, "dc1", testrpc.WithToken("root"))

	client := a.Client()
	client.AddHeader("X-Miso-Token", "root")

	for _, policy := range structs.ACLBuiltinPolicies {
		name := fmt.Sprintf("%s policy", policy.Name)
		t.Run(name, func(t *testing.T) {
			id, err := GetPolicyIDFromPartial(client, policy.Name)
			require.NoError(t, err)
			require.Equal(t, policy.ID, id)
		})
	}
}
