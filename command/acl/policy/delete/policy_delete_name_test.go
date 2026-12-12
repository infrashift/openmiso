// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package policydelete

import (
	"testing"

	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/infrashift/openmiso/testrpc"
)

// TestPolicyDeleteCommand_UnknownName checks that -name with a policy that
// does not exist gives an error, and not a panic.
func TestPolicyDeleteCommand_UnknownName(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := agent.NewTestAgent(t, `
		primary_datacenter: "dc1"
		acl: {
			enabled: true
			tokens: initial_management_file: "`+testutil.SecretFile(t, "root")+`"
		}
	`)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForLeader(t, a.RPC, "dc1")

	ui := cli.NewMockUi()
	code := New(ui).Run([]string{
		"-http-addr=" + a.HTTPAddr(),
		"-token=root",
		"-name=does-not-exist",
	})
	require.Equal(t, 1, code)
	require.Contains(t, ui.ErrorWriter.String(), "does-not-exist")
}
