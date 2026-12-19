// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agenttokens

import (
	"strings"
	"testing"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/infrashift/openmiso/testrpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentTokensCommand_noTabs(t *testing.T) {
	t.Parallel()

	if strings.ContainsRune(New(cli.NewMockUi()).Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

func TestAgentTokensCommand(t *testing.T) {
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
	cmd := New(ui)

	// Create a token to set
	client := a.Client()

	token, _, err := client.ACL().TokenCreate(
		&api.ACLToken{Description: "test"},
		&api.WriteOptions{Token: "root"},
	)
	assert.NoError(t, err)

	// default token
	{
		args := []string{
			"-http-addr=" + a.HTTPAddr(),
			"default",
			token.SecretID,
		}

		code := cmd.Run(args)
		assert.Equal(t, code, 0)
		assert.Empty(t, ui.ErrorWriter.String())
	}

	// agent token
	{
		args := []string{
			"-http-addr=" + a.HTTPAddr(),
			"agent",
			token.SecretID,
		}

		code := cmd.Run(args)
		assert.Equal(t, code, 0)
		assert.Empty(t, ui.ErrorWriter.String())
	}

	// recovery token
	{
		args := []string{
			"-http-addr=" + a.HTTPAddr(),
			"recovery",
			token.SecretID,
		}

		code := cmd.Run(args)
		assert.Equal(t, code, 0)
		assert.Empty(t, ui.ErrorWriter.String())
	}

	// replication token
	{
		args := []string{
			"-http-addr=" + a.HTTPAddr(),
			"replication",
			token.SecretID,
		}

		code := cmd.Run(args)
		assert.Equal(t, code, 0)
		assert.Empty(t, ui.ErrorWriter.String())
	}
	// config_file_service_registration token
	{
		args := []string{
			"-http-addr=" + a.HTTPAddr(),
			"config_file_service_registration",
			token.SecretID,
		}

		code := cmd.Run(args)
		assert.Equal(t, code, 0)
		assert.Empty(t, ui.ErrorWriter.String())
	}

	// dns token
	{
		args := []string{
			"-http-addr=" + a.HTTPAddr(),
			"dns",
			token.SecretID,
		}

		code := cmd.Run(args)
		assert.Equal(t, code, 0)
		assert.Empty(t, ui.ErrorWriter.String())
		assert.Contains(t, ui.OutputWriter.String(), `ACL token "dns" set successfully`)
	}
}

func TestAgentTokensCommand_args(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		args []string
		want string
	}{
		"no arguments":     {nil, "Error! Missing TYPE and TOKEN arguments"},
		"type only":        {[]string{"agent"}, "Error! Missing TOKEN argument"},
		"config type only": {[]string{"config_file_service_registration"}, "Error! Missing TOKEN argument"},
		"dns type only":    {[]string{"dns"}, "Error! Missing TOKEN argument"},
		"token only":       {[]string{"c4d0f8df-3aba-4ab6-a7a0-35b760dc29a1"}, "Error! Missing TYPE argument"},
		"too many":         {[]string{"agent", "a", "b"}, "Error! Too many arguments: expected 2 got 3"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ui := cli.NewMockUi()
			code := New(ui).Run(tc.args)
			require.Equal(t, 1, code)
			require.Contains(t, ui.ErrorWriter.String(), tc.want)
		})
	}
}
