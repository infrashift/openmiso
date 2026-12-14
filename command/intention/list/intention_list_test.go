// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package list

import (
	"strings"
	"testing"

	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
)

func TestIntentionListCommand_noTabs(t *testing.T) {
	t.Parallel()
	if strings.ContainsRune(New(cli.NewMockUi()).Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

func TestIntentionListCommand(t *testing.T) {
	t.Parallel()
	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	client := a.Client()

	// Create the intention
	var id string
	{
		var err error
		// Use a retry in 1.9 and later. The server can refuse an intention
		// write while it moves the intentions to config entries.
		retry.Run(t, func(r *retry.R) {
			//nolint:staticcheck // SA1019: the test needs the intention ID from the old API.
			id, _, err = client.Connect().IntentionCreate(&api.Intention{
				SourceName:      "web",
				DestinationName: "db",
				Action:          api.IntentionActionAllow,
			}, nil)
			require.NoError(r, err)
		})
	}

	// List all intentions
	ui := cli.NewMockUi()
	cmd := New(ui)
	args := []string{"-http-addr=" + a.HTTPAddr()}

	require.Equal(t, 0, cmd.Run(args), ui.ErrorWriter.String())
	require.Contains(t, ui.OutputWriter.String(), id)
}
