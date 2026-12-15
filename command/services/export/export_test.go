package export

import (
	"strings"
	"testing"

	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/testrpc"
)

func TestExportCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()

	t.Run("help output should have no tabs", func(t *testing.T) {
		if strings.ContainsRune(New(cli.NewMockUi()).Help(), '\t') {
			t.Fatal("help has tabs")
		}
	})

	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForTestAgent(t, a.RPC, "dc1")
	t.Run("peer or partition is required", func(t *testing.T) {
		ui := cli.NewMockUi()
		cmd := New(ui)

		args := []string{
			"-name=testservice",
		}

		code := cmd.Run(args)
		require.Equal(t, 1, code, "err: %s", ui.ErrorWriter.String())
		require.Contains(t, ui.ErrorWriter.String(), "Missing the required -consumer-peers or -consumer-partitions flag")
	})
	t.Run("service name is required", func(t *testing.T) {
		ui := cli.NewMockUi()
		cmd := New(ui)

		args := []string{}

		code := cmd.Run(args)
		require.Equal(t, 1, code, "err: %s", ui.ErrorWriter.String())
		require.Contains(t, ui.ErrorWriter.String(), "Missing the required -name flag")
	})

	t.Run("valid peer name is required", func(t *testing.T) {
		ui := cli.NewMockUi()
		cmd := New(ui)

		args := []string{
			"-name=testservice",
			"-consumer-peers=a,",
		}

		code := cmd.Run(args)
		require.Equal(t, 1, code, "err: %s", ui.ErrorWriter.String())
		require.Contains(t, ui.ErrorWriter.String(), "Invalid peer")
	})

	t.Run("valid partition name is required", func(t *testing.T) {
		ui := cli.NewMockUi()
		cmd := New(ui)

		args := []string{
			"-name=testservice",
			"-consumer-partitions=a,",
		}

		code := cmd.Run(args)
		require.Equal(t, 1, code, "err: %s", ui.ErrorWriter.String())
		require.Contains(t, ui.ErrorWriter.String(), "Invalid partition")
	})

	t.Run("read error names the partition", func(t *testing.T) {
		ui := cli.NewMockUi()
		cmd := New(ui)

		args := []string{
			"-http-addr=" + a.HTTPAddr(),
			"-partition=other",
			"-name=testservice",
			"-consumer-peers=a",
		}

		code := cmd.Run(args)
		require.Equal(t, 1, code)
		require.Contains(t, ui.ErrorWriter.String(), "Error reading config entry exported-services/other")
	})

	t.Run("initial config entry should be created w/ peers", func(t *testing.T) {
		ui := cli.NewMockUi()
		cmd := New(ui)

		args := []string{
			"-http-addr=" + a.HTTPAddr(),
			"-name=testservice",
			"-consumer-peers=a,b",
		}

		code := cmd.Run(args)
		require.Equal(t, 0, code)
		require.Contains(t, ui.OutputWriter.String(), "Successfully exported service")
	})

	t.Run("existing config entry should be updated w/ new peers", func(t *testing.T) {
		ui := cli.NewMockUi()

		args := []string{
			"-http-addr=" + a.HTTPAddr(),
			"-name=testservice",
			"-consumer-peers=a,b",
		}

		code := New(ui).Run(args)
		require.Equal(t, 0, code)
		require.Contains(t, ui.OutputWriter.String(), `Successfully exported service "testservice" to cluster peers "a,b"`)

		args = []string{
			"-http-addr=" + a.HTTPAddr(),
			"-name=testservice",
			"-consumer-peers=c",
		}

		code = New(ui).Run(args)
		require.Equal(t, 0, code)
		require.Contains(t, ui.OutputWriter.String(), `Successfully exported service "testservice" to cluster peers "c"`)
	})

	// An export to a partition is valid since ADR-0025 batch 7c.
	t.Run("a partition can be a consumer", func(t *testing.T) {
		ui := cli.NewMockUi()

		args := []string{
			"-http-addr=" + a.HTTPAddr(),
			"-name=partitioned",
			"-consumer-partitions=a,b",
		}

		code := New(ui).Run(args)
		require.Equal(t, 0, code, "err: %s", ui.ErrorWriter.String())
		require.Contains(t, ui.OutputWriter.String(), `Successfully exported service "partitioned" to partitions "a,b"`)

		entry, _, err := a.Client().ConfigEntries().Get(api.ExportedServices, "default", nil)
		require.NoError(t, err)
		exports, ok := entry.(*api.ExportedServicesConfigEntry)
		require.True(t, ok)
		require.Contains(t, exports.Services, api.ExportedService{
			Name:      "partitioned",
			Consumers: []api.ServiceConsumer{{Partition: "a"}, {Partition: "b"}},
		})
	})

	t.Run("a partition cannot be its own consumer", func(t *testing.T) {
		ui := cli.NewMockUi()

		args := []string{
			"-http-addr=" + a.HTTPAddr(),
			"-name=partitioned",
			"-consumer-partitions=default",
		}

		code := New(ui).Run(args)
		require.Equal(t, 1, code)
		require.Contains(t, ui.ErrorWriter.String(), "a partition cannot export a service to itself")
	})
}

// TestExportCommand_duplicateConsumers verifies that a peer or a partition
// that the flag gives two times gets only one consumer. The old code added two
// consumers for the same peer.
func TestExportCommand_duplicateConsumers(t *testing.T) {
	t.Parallel()

	c := New(cli.NewMockUi())
	c.serviceName = "web"
	peers := []string{"a", "a"}
	partitions := []string{"p", "p"}
	want := []api.ServiceConsumer{{Peer: "a"}, {Partition: "p"}}

	cfg := c.initializeConfigEntry("default", peers, partitions)
	require.Len(t, cfg.Services, 1)
	require.Equal(t, want, cfg.Services[0].Consumers)

	cfg = &api.ExportedServicesConfigEntry{
		Name: "default",
		Services: []api.ExportedService{
			{Name: "web", Consumers: []api.ServiceConsumer{{Peer: "b"}}},
		},
	}
	cfg = c.updateConfigEntry(cfg, peers, partitions)
	require.Len(t, cfg.Services, 1)
	require.Equal(t, append([]api.ServiceConsumer{{Peer: "b"}}, want...), cfg.Services[0].Consumers)
}
