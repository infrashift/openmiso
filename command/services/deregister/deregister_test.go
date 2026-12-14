// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package deregister

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/api"
	"github.com/stretchr/testify/require"
)

func TestCommand_noTabs(t *testing.T) {
	t.Parallel()
	if strings.ContainsRune(New(nil).Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

func TestCommand_Validation(t *testing.T) {
	t.Parallel()

	ui := cli.NewMockUi()
	c := New(ui)

	cases := map[string]struct {
		args   []string
		output string
	}{
		"no args or id": {
			[]string{},
			"at least one",
		},
		"args and -id": {
			[]string{"-id", "web", "foo.json"},
			"not both",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c.init()

			// Clear the buffers before each case.
			if ui.ErrorWriter != nil {
				ui.ErrorWriter.Reset()
			}
			if ui.OutputWriter != nil {
				ui.OutputWriter.Reset()
			}

			require.Equal(t, 1, c.Run(tc.args))
			output := ui.ErrorWriter.String()
			require.Contains(t, output, tc.output)
		})
	}
}

func TestCommand_File_id(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()

	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	client := a.Client()

	// Register a service
	require.NoError(t, client.Agent().ServiceRegister(&api.AgentServiceRegistration{
		Name: "web",
	}))
	require.NoError(t, client.Agent().ServiceRegister(&api.AgentServiceRegistration{
		Name: "db",
	}))

	ui := cli.NewMockUi()
	c := New(ui)

	contents := `{ "services": { "web": { "Name": "foo" } } }`
	f := testFile(t, "json", contents)

	args := []string{
		"-http-addr=" + a.HTTPAddr(),
		f,
	}

	require.Equal(t, 0, c.Run(args), ui.ErrorWriter.String())

	svcs, err := client.Agent().Services()
	require.NoError(t, err)
	require.Len(t, svcs, 1)
	require.NotNil(t, svcs["db"])
}

func TestCommand_File_nameOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()

	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	client := a.Client()

	// Register a service
	require.NoError(t, client.Agent().ServiceRegister(&api.AgentServiceRegistration{
		Name: "web",
	}))
	require.NoError(t, client.Agent().ServiceRegister(&api.AgentServiceRegistration{
		Name: "db",
	}))

	ui := cli.NewMockUi()
	c := New(ui)

	contents := `{ "services": { "web": {} } }`
	f := testFile(t, "json", contents)

	args := []string{
		"-http-addr=" + a.HTTPAddr(),
		f,
	}

	require.Equal(t, 0, c.Run(args), ui.ErrorWriter.String())

	svcs, err := client.Agent().Services()
	require.NoError(t, err)
	require.Len(t, svcs, 1)
	require.NotNil(t, svcs["db"])
}

func TestCommand_Flag(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()

	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	client := a.Client()

	// Register a service
	require.NoError(t, client.Agent().ServiceRegister(&api.AgentServiceRegistration{
		Name: "web",
	}))
	require.NoError(t, client.Agent().ServiceRegister(&api.AgentServiceRegistration{
		Name: "db",
	}))

	ui := cli.NewMockUi()
	c := New(ui)

	args := []string{
		"-http-addr=" + a.HTTPAddr(),
		"-id", "web",
	}

	require.Equal(t, 0, c.Run(args), ui.ErrorWriter.String())

	svcs, err := client.Agent().Services()
	require.NoError(t, err)
	require.Len(t, svcs, 1)
	require.NotNil(t, svcs["db"])
}

// TestCommand_FlagUnknownID verifies that the error line names the ID of the
// service. The old code wrote the empty service name.
func TestCommand_FlagUnknownID(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()

	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })

	ui := cli.NewMockUi()
	c := New(ui)

	args := []string{
		"-http-addr=" + a.HTTPAddr(),
		"-id", "no-such-service",
	}

	require.Equal(t, 1, c.Run(args))
	require.Contains(t, ui.ErrorWriter.String(), `Error deregistering service "no-such-service"`)
}

// testFile writes the contents to a new file with the suffix as its
// extension. It returns the path of the file.
func testFile(t *testing.T, suffix, contents string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "register-test-file."+suffix)
	if err := os.WriteFile(name, []byte(contents), 0o600); err != nil {
		t.Fatalf("err: %s", err)
	}
	return name
}
