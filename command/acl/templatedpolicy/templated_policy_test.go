// SPDX-License-Identifier: MPL-2.0

package templatedpolicy_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/agent/consul/authmethod/testauth"
	"github.com/infrashift/openmiso/api"
	brcreate "github.com/infrashift/openmiso/command/acl/bindingrule/create"
	brupdate "github.com/infrashift/openmiso/command/acl/bindingrule/update"
	rolecreate "github.com/infrashift/openmiso/command/acl/role/create"
	roleupdate "github.com/infrashift/openmiso/command/acl/role/update"
	"github.com/infrashift/openmiso/command/acl/templatedpolicy"
	templatedpolicylist "github.com/infrashift/openmiso/command/acl/templatedpolicy/list"
	templatedpolicypreview "github.com/infrashift/openmiso/command/acl/templatedpolicy/preview"
	templatedpolicyread "github.com/infrashift/openmiso/command/acl/templatedpolicy/read"
	tokencreate "github.com/infrashift/openmiso/command/acl/token/create"
	tokenread "github.com/infrashift/openmiso/command/acl/token/read"
	tokenupdate "github.com/infrashift/openmiso/command/acl/token/update"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/infrashift/openmiso/testrpc"
)

func TestTemplatedPolicyCommands_noTabs(t *testing.T) {
	t.Parallel()
	ui := cli.NewMockUi()
	for _, cmd := range []cli.Command{
		templatedpolicy.New(), templatedpolicylist.New(ui), templatedpolicyread.New(ui), templatedpolicypreview.New(ui),
	} {
		require.NotContains(t, cmd.Help(), "\t")
	}
}

// runner runs commands against one agent.
type runner struct {
	addr string
}

// run runs the command and returns its output. The command must have the exit
// code.
func (r *runner) run(t *testing.T, ui *cli.MockUi, cmd cli.Command, code int, args ...string) string {
	t.Helper()
	args = append([]string{"-http-addr=" + r.addr, "-token=root"}, args...)
	require.Equal(t, code, cmd.Run(args), ui.ErrorWriter.String())
	if code != 0 {
		return ui.ErrorWriter.String()
	}
	return ui.OutputWriter.String()
}

func TestTemplatedPolicyCommands(t *testing.T) {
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
	testrpc.WaitForTestAgent(t, a.RPC, "dc1", testrpc.WithToken("root"))
	r := &runner{addr: a.HTTPAddr()}

	t.Run("show", func(t *testing.T) { testShow(t, r) })
	t.Run("token", func(t *testing.T) { testToken(t, r) })
	t.Run("role", func(t *testing.T) { testRole(t, r) })
	t.Run("binding rule", func(t *testing.T) { testBindingRule(t, r, a.Client()) })
}

func testShow(t *testing.T, r *runner) {
	ui := cli.NewMockUi()
	out := r.run(t, ui, templatedpolicylist.New(ui), 0)
	require.Equal(t, "builtin/dns\nbuiltin/node\nbuiltin/nomad-server\nbuiltin/service\n", out)

	ui = cli.NewMockUi()
	out = r.run(t, ui, templatedpolicyread.New(ui), 0, "-name=builtin/service")
	require.Contains(t, out, "Name: String - Required")
	require.Contains(t, out, "-templated-policy builtin/service -var name:api")
	ui = cli.NewMockUi()
	out = r.run(t, ui, templatedpolicyread.New(ui), 0, "-name=builtin/dns", "-format=json")
	var template api.ACLTemplatedPolicyResponse
	require.NoError(t, json.Unmarshal([]byte(out), &template))
	require.Equal(t, "builtin/dns", template.TemplateName)
	ui = cli.NewMockUi()
	require.Contains(t, r.run(t, ui, templatedpolicyread.New(ui), 1), "-name")
	ui = cli.NewMockUi()
	require.Contains(t, r.run(t, ui, templatedpolicyread.New(ui), 1, "-name=x"), "not found")

	ui = cli.NewMockUi()
	out = r.run(t, ui, templatedpolicypreview.New(ui), 0, "-name=builtin/service", "-var=name:api")
	require.Contains(t, out, `service: "api-sidecar-proxy": policy: "write"`)
	ui = cli.NewMockUi()
	require.Contains(t, r.run(t, ui, templatedpolicypreview.New(ui), 1, "-name=builtin/service"), "needs the variable Name")
}

func testToken(t *testing.T, r *runner) {
	ui := cli.NewMockUi()
	out := r.run(t, ui, tokencreate.New(ui), 0, "-templated-policy=builtin/service", "-var=name:api", "-format=json")
	var token api.ACLToken
	require.NoError(t, json.Unmarshal([]byte(out), &token))
	require.Len(t, token.TemplatedPolicies, 1)

	ui = cli.NewMockUi()
	out = r.run(t, ui, tokenupdate.New(ui), 0, "-accessor-id="+token.AccessorID, "-append-templated-policy=builtin/dns")
	require.Contains(t, out, "Templated Policies:\n   builtin/service (Name: api)\n   builtin/dns\n")
	ui = cli.NewMockUi()
	out = r.run(t, ui, tokenupdate.New(ui), 0, "-accessor-id="+token.AccessorID, "-description=new")
	require.Contains(t, out, "builtin/service (Name: api)\n   builtin/dns\n")

	ui = cli.NewMockUi()
	out = r.run(t, ui, tokenread.New(ui), 0, "-accessor-id="+token.AccessorID, "-expanded")
	require.Contains(t, out, "synthetic policy generated from templated policy: builtin/service")
	require.Contains(t, out, `service: "api": policy: "write"`)

	ui = cli.NewMockUi()
	out = r.run(t, ui, tokenupdate.New(ui), 0, "-accessor-id="+token.AccessorID, "-templated-policy=builtin/nomad-server")
	require.Contains(t, out, "builtin/nomad-server")
	require.NotContains(t, out, "builtin/dns")
}

func testRole(t *testing.T, r *runner) {
	ui := cli.NewMockUi()
	out := r.run(t, ui, rolecreate.New(ui), 0, "-name=r1", "-templated-policy=builtin/node", "-var=name:n1")
	require.Contains(t, out, "builtin/node (Name: n1)")
	id := strings.Fields(out)[1]

	ui = cli.NewMockUi()
	out = r.run(t, ui, roleupdate.New(ui), 0, "-id="+id, "-templated-policy=builtin/dns")
	require.Contains(t, out, "builtin/node (Name: n1)\n   builtin/dns")
	ui = cli.NewMockUi()
	out = r.run(t, ui, roleupdate.New(ui), 0, "-id="+id, "-name=r1", "-no-merge", "-templated-policy=builtin/dns")
	require.NotContains(t, out, "builtin/node")
}

func testBindingRule(t *testing.T, r *runner, client *api.Client) {
	session := testauth.StartSession()
	t.Cleanup(func() { testauth.ResetSession(session) })
	testauth.InstallSessionToken(session, "bearer-1", "default", "web-1", "uid-1")
	_, _, err := client.ACL().AuthMethodCreate(&api.ACLAuthMethod{
		Name: "m", Type: "testing", Config: map[string]interface{}{"SessionID": session},
	}, &api.WriteOptions{Token: "root"})
	require.NoError(t, err)

	ui := cli.NewMockUi()
	out := r.run(t, ui, brcreate.New(ui), 0, "-method=m", "-bind-type=templated-policy",
		"-bind-name=builtin/service", "-bind-vars=name:${serviceaccount.name}")
	require.Contains(t, out, "BindVars:     Name: ${serviceaccount.name}")
	id := strings.Fields(out)[1]

	token, _, err := client.ACL().Login(&api.ACLLoginParams{AuthMethod: "m", BearerToken: "bearer-1"}, nil)
	require.NoError(t, err)
	require.Equal(t, []*api.ACLTemplatedPolicy{{
		TemplateName: "builtin/service", TemplateVariables: &api.ACLTemplatedPolicyVariables{Name: "web-1"},
	}}, token.TemplatedPolicies)

	ui = cli.NewMockUi()
	out = r.run(t, ui, brupdate.New(ui), 0, "-id="+id, "-description=d")
	require.Contains(t, out, "BindVars:     Name: ${serviceaccount.name}")
	ui = cli.NewMockUi()
	out = r.run(t, ui, brupdate.New(ui), 0, "-id="+id, "-bind-vars=name:web")
	require.Contains(t, out, "BindVars:     Name: web")
	ui = cli.NewMockUi()
	out = r.run(t, ui, brupdate.New(ui), 0, "-id="+id, "-bind-type=service", "-bind-name=web")
	require.NotContains(t, out, "BindVars")
}
