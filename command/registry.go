// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package command registers the subcommands of the miso binary.
package command

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/infrashift/openmiso/command/acl"
	aclagent "github.com/infrashift/openmiso/command/acl/agenttokens"
	aclam "github.com/infrashift/openmiso/command/acl/authmethod"
	aclamcreate "github.com/infrashift/openmiso/command/acl/authmethod/create"
	aclamdelete "github.com/infrashift/openmiso/command/acl/authmethod/delete"
	aclamlist "github.com/infrashift/openmiso/command/acl/authmethod/list"
	aclamread "github.com/infrashift/openmiso/command/acl/authmethod/read"
	aclamupdate "github.com/infrashift/openmiso/command/acl/authmethod/update"
	aclbr "github.com/infrashift/openmiso/command/acl/bindingrule"
	aclbrcreate "github.com/infrashift/openmiso/command/acl/bindingrule/create"
	aclbrdelete "github.com/infrashift/openmiso/command/acl/bindingrule/delete"
	aclbrlist "github.com/infrashift/openmiso/command/acl/bindingrule/list"
	aclbrread "github.com/infrashift/openmiso/command/acl/bindingrule/read"
	aclbrupdate "github.com/infrashift/openmiso/command/acl/bindingrule/update"
	aclbootstrap "github.com/infrashift/openmiso/command/acl/bootstrap"
	aclpolicy "github.com/infrashift/openmiso/command/acl/policy"
	aclpcreate "github.com/infrashift/openmiso/command/acl/policy/create"
	aclpdelete "github.com/infrashift/openmiso/command/acl/policy/delete"
	aclplist "github.com/infrashift/openmiso/command/acl/policy/list"
	aclpread "github.com/infrashift/openmiso/command/acl/policy/read"
	aclpupdate "github.com/infrashift/openmiso/command/acl/policy/update"
	aclrole "github.com/infrashift/openmiso/command/acl/role"
	aclrcreate "github.com/infrashift/openmiso/command/acl/role/create"
	aclrdelete "github.com/infrashift/openmiso/command/acl/role/delete"
	aclrlist "github.com/infrashift/openmiso/command/acl/role/list"
	aclrread "github.com/infrashift/openmiso/command/acl/role/read"
	aclrupdate "github.com/infrashift/openmiso/command/acl/role/update"
	acltp "github.com/infrashift/openmiso/command/acl/templatedpolicy"
	acltplist "github.com/infrashift/openmiso/command/acl/templatedpolicy/list"
	acltppreview "github.com/infrashift/openmiso/command/acl/templatedpolicy/preview"
	acltpread "github.com/infrashift/openmiso/command/acl/templatedpolicy/read"
	acltoken "github.com/infrashift/openmiso/command/acl/token"
	acltclone "github.com/infrashift/openmiso/command/acl/token/clone"
	acltcreate "github.com/infrashift/openmiso/command/acl/token/create"
	acltdelete "github.com/infrashift/openmiso/command/acl/token/delete"
	acltlist "github.com/infrashift/openmiso/command/acl/token/list"
	acltread "github.com/infrashift/openmiso/command/acl/token/read"
	acltupdate "github.com/infrashift/openmiso/command/acl/token/update"
	"github.com/infrashift/openmiso/command/agent"
	"github.com/infrashift/openmiso/command/catalog"
	catlistdc "github.com/infrashift/openmiso/command/catalog/list/dc"
	catlistnodes "github.com/infrashift/openmiso/command/catalog/list/nodes"
	catlistsvc "github.com/infrashift/openmiso/command/catalog/list/services"
	"github.com/infrashift/openmiso/command/config"
	configdelete "github.com/infrashift/openmiso/command/config/delete"
	configlist "github.com/infrashift/openmiso/command/config/list"
	configread "github.com/infrashift/openmiso/command/config/read"
	configwrite "github.com/infrashift/openmiso/command/config/write"
	"github.com/infrashift/openmiso/command/connect"
	"github.com/infrashift/openmiso/command/connect/ca"
	caget "github.com/infrashift/openmiso/command/connect/ca/get"
	caset "github.com/infrashift/openmiso/command/connect/ca/set"
	"github.com/infrashift/openmiso/command/connect/envoy"
	pipebootstrap "github.com/infrashift/openmiso/command/connect/envoy/pipe-bootstrap"
	"github.com/infrashift/openmiso/command/connect/expose"
	"github.com/infrashift/openmiso/command/connect/proxy"
	"github.com/infrashift/openmiso/command/connect/redirecttraffic"
	"github.com/infrashift/openmiso/command/debug"
	"github.com/infrashift/openmiso/command/event"
	"github.com/infrashift/openmiso/command/exec"
	"github.com/infrashift/openmiso/command/forceleave"
	"github.com/infrashift/openmiso/command/info"
	"github.com/infrashift/openmiso/command/intention"
	ixncheck "github.com/infrashift/openmiso/command/intention/check"
	ixncreate "github.com/infrashift/openmiso/command/intention/create"
	ixndelete "github.com/infrashift/openmiso/command/intention/delete"
	ixnget "github.com/infrashift/openmiso/command/intention/get"
	ixnlist "github.com/infrashift/openmiso/command/intention/list"
	ixnmatch "github.com/infrashift/openmiso/command/intention/match"
	"github.com/infrashift/openmiso/command/join"
	"github.com/infrashift/openmiso/command/keygen"
	"github.com/infrashift/openmiso/command/keyring"
	"github.com/infrashift/openmiso/command/kv"
	kvdel "github.com/infrashift/openmiso/command/kv/del"
	kvexp "github.com/infrashift/openmiso/command/kv/exp"
	kvget "github.com/infrashift/openmiso/command/kv/get"
	kvimp "github.com/infrashift/openmiso/command/kv/imp"
	kvput "github.com/infrashift/openmiso/command/kv/put"
	"github.com/infrashift/openmiso/command/leave"
	"github.com/infrashift/openmiso/command/lock"
	"github.com/infrashift/openmiso/command/login"
	"github.com/infrashift/openmiso/command/logout"
	"github.com/infrashift/openmiso/command/maint"
	"github.com/infrashift/openmiso/command/members"
	"github.com/infrashift/openmiso/command/monitor"
	"github.com/infrashift/openmiso/command/namespace"
	nsdelete "github.com/infrashift/openmiso/command/namespace/delete"
	nslist "github.com/infrashift/openmiso/command/namespace/list"
	nsread "github.com/infrashift/openmiso/command/namespace/read"
	nsupsert "github.com/infrashift/openmiso/command/namespace/upsert"
	nswrite "github.com/infrashift/openmiso/command/namespace/write"
	"github.com/infrashift/openmiso/command/operator"
	operauto "github.com/infrashift/openmiso/command/operator/autopilot"
	operautoget "github.com/infrashift/openmiso/command/operator/autopilot/get"
	operautoset "github.com/infrashift/openmiso/command/operator/autopilot/set"
	operautostate "github.com/infrashift/openmiso/command/operator/autopilot/state"
	operraft "github.com/infrashift/openmiso/command/operator/raft"
	operraftlist "github.com/infrashift/openmiso/command/operator/raft/listpeers"
	operraftremove "github.com/infrashift/openmiso/command/operator/raft/removepeer"
	"github.com/infrashift/openmiso/command/operator/raft/transferleader"
	"github.com/infrashift/openmiso/command/operator/usage"
	"github.com/infrashift/openmiso/command/operator/usage/instances"
	"github.com/infrashift/openmiso/command/partition"
	apdelete "github.com/infrashift/openmiso/command/partition/delete"
	aplist "github.com/infrashift/openmiso/command/partition/list"
	apread "github.com/infrashift/openmiso/command/partition/read"
	apupsert "github.com/infrashift/openmiso/command/partition/upsert"
	apwrite "github.com/infrashift/openmiso/command/partition/write"
	"github.com/infrashift/openmiso/command/peering"
	peerdelete "github.com/infrashift/openmiso/command/peering/delete"
	peerestablish "github.com/infrashift/openmiso/command/peering/establish"
	peergenerate "github.com/infrashift/openmiso/command/peering/generate"
	peerlist "github.com/infrashift/openmiso/command/peering/list"
	peerread "github.com/infrashift/openmiso/command/peering/read"
	"github.com/infrashift/openmiso/command/reload"
	"github.com/infrashift/openmiso/command/rtt"
	"github.com/infrashift/openmiso/command/services"
	svcsderegister "github.com/infrashift/openmiso/command/services/deregister"
	svcsexport "github.com/infrashift/openmiso/command/services/export"
	svcsregister "github.com/infrashift/openmiso/command/services/register"
	"github.com/infrashift/openmiso/command/snapshot"
	snapagent "github.com/infrashift/openmiso/command/snapshot/agent"
	snapinspect "github.com/infrashift/openmiso/command/snapshot/inspect"
	snaprestore "github.com/infrashift/openmiso/command/snapshot/restore"
	snapsave "github.com/infrashift/openmiso/command/snapshot/save"
	"github.com/infrashift/openmiso/command/tls"
	tlsca "github.com/infrashift/openmiso/command/tls/ca"
	tlscacreate "github.com/infrashift/openmiso/command/tls/ca/create"
	tlscert "github.com/infrashift/openmiso/command/tls/cert"
	tlscertcreate "github.com/infrashift/openmiso/command/tls/cert/create"
	"github.com/infrashift/openmiso/command/troubleshoot"
	troubleshootproxy "github.com/infrashift/openmiso/command/troubleshoot/proxy"
	troubleshootupstreams "github.com/infrashift/openmiso/command/troubleshoot/upstreams"
	"github.com/infrashift/openmiso/command/version"
	"github.com/infrashift/openmiso/command/watch"

	mcli "github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/lib/assert"

	"github.com/infrashift/openmiso/command/cli"
)

// RegisteredCommands returns the factory of each command, by the name of the
// command, in the format that the CLI needs.
func RegisteredCommands(ui cli.UI) map[string]mcli.CommandFactory {
	registry := map[string]mcli.CommandFactory{}
	groups := [][]entry{aclEntries(), agentToKVEntries(), leaveToPeeringEntries(), reloadToWatchEntries()}
	for _, group := range groups {
		registerCommands(ui, registry, group...)
	}
	registerEnterpriseCommands(ui, registry)
	return registry
}

// aclEntries returns the entries of the acl commands.
func aclEntries() []entry {
	return []entry{
		{"acl", func(cli.UI) (cli.Command, error) { return acl.New(), nil }},
		{"acl bootstrap", func(ui cli.UI) (cli.Command, error) { return aclbootstrap.New(ui), nil }},
		{"acl policy", func(cli.UI) (cli.Command, error) { return aclpolicy.New(), nil }},
		{"acl policy create", func(ui cli.UI) (cli.Command, error) { return aclpcreate.New(ui), nil }},
		{"acl policy list", func(ui cli.UI) (cli.Command, error) { return aclplist.New(ui), nil }},
		{"acl policy read", func(ui cli.UI) (cli.Command, error) { return aclpread.New(ui), nil }},
		{"acl policy update", func(ui cli.UI) (cli.Command, error) { return aclpupdate.New(ui), nil }},
		{"acl policy delete", func(ui cli.UI) (cli.Command, error) { return aclpdelete.New(ui), nil }},
		{"acl templated-policy", func(cli.UI) (cli.Command, error) { return acltp.New(), nil }},
		{"acl templated-policy list", func(ui cli.UI) (cli.Command, error) { return acltplist.New(ui), nil }},
		{"acl templated-policy read", func(ui cli.UI) (cli.Command, error) { return acltpread.New(ui), nil }},
		{"acl templated-policy preview", func(ui cli.UI) (cli.Command, error) { return acltppreview.New(ui), nil }},
		{"acl set-agent-token", func(ui cli.UI) (cli.Command, error) { return aclagent.New(ui), nil }},
		{"acl token", func(cli.UI) (cli.Command, error) { return acltoken.New(), nil }},
		{"acl token create", func(ui cli.UI) (cli.Command, error) { return acltcreate.New(ui), nil }},
		{"acl token clone", func(ui cli.UI) (cli.Command, error) { return acltclone.New(ui), nil }},
		{"acl token list", func(ui cli.UI) (cli.Command, error) { return acltlist.New(ui), nil }},
		{"acl token read", func(ui cli.UI) (cli.Command, error) { return acltread.New(ui), nil }},
		{"acl token update", func(ui cli.UI) (cli.Command, error) { return acltupdate.New(ui), nil }},
		{"acl token delete", func(ui cli.UI) (cli.Command, error) { return acltdelete.New(ui), nil }},
		{"acl role", func(cli.UI) (cli.Command, error) { return aclrole.New(), nil }},
		{"acl role create", func(ui cli.UI) (cli.Command, error) { return aclrcreate.New(ui), nil }},
		{"acl role list", func(ui cli.UI) (cli.Command, error) { return aclrlist.New(ui), nil }},
		{"acl role read", func(ui cli.UI) (cli.Command, error) { return aclrread.New(ui), nil }},
		{"acl role update", func(ui cli.UI) (cli.Command, error) { return aclrupdate.New(ui), nil }},
		{"acl role delete", func(ui cli.UI) (cli.Command, error) { return aclrdelete.New(ui), nil }},
		{"acl auth-method", func(cli.UI) (cli.Command, error) { return aclam.New(), nil }},
		{"acl auth-method create", func(ui cli.UI) (cli.Command, error) { return aclamcreate.New(ui), nil }},
		{"acl auth-method list", func(ui cli.UI) (cli.Command, error) { return aclamlist.New(ui), nil }},
		{"acl auth-method read", func(ui cli.UI) (cli.Command, error) { return aclamread.New(ui), nil }},
		{"acl auth-method update", func(ui cli.UI) (cli.Command, error) { return aclamupdate.New(ui), nil }},
		{"acl auth-method delete", func(ui cli.UI) (cli.Command, error) { return aclamdelete.New(ui), nil }},
		{"acl binding-rule", func(cli.UI) (cli.Command, error) { return aclbr.New(), nil }},
		{"acl binding-rule create", func(ui cli.UI) (cli.Command, error) { return aclbrcreate.New(ui), nil }},
		{"acl binding-rule list", func(ui cli.UI) (cli.Command, error) { return aclbrlist.New(ui), nil }},
		{"acl binding-rule read", func(ui cli.UI) (cli.Command, error) { return aclbrread.New(ui), nil }},
		{"acl binding-rule update", func(ui cli.UI) (cli.Command, error) { return aclbrupdate.New(ui), nil }},
		{"acl binding-rule delete", func(ui cli.UI) (cli.Command, error) { return aclbrdelete.New(ui), nil }},
	}
}

// agentToKVEntries returns the entries of the commands from agent to kv.
func agentToKVEntries() []entry {
	return []entry{
		{"agent", func(ui cli.UI) (cli.Command, error) { return agent.New(ui), nil }},
		{"catalog", func(cli.UI) (cli.Command, error) { return catalog.New(), nil }},
		{"catalog datacenters", func(ui cli.UI) (cli.Command, error) { return catlistdc.New(ui), nil }},
		{"catalog nodes", func(ui cli.UI) (cli.Command, error) { return catlistnodes.New(ui), nil }},
		{"catalog services", func(ui cli.UI) (cli.Command, error) { return catlistsvc.New(ui), nil }},
		{"config", func(cli.UI) (cli.Command, error) { return config.New(), nil }},
		{"config delete", func(ui cli.UI) (cli.Command, error) { return configdelete.New(ui), nil }},
		{"config list", func(ui cli.UI) (cli.Command, error) { return configlist.New(ui), nil }},
		{"config read", func(ui cli.UI) (cli.Command, error) { return configread.New(ui), nil }},
		{"config write", func(ui cli.UI) (cli.Command, error) { return configwrite.New(ui), nil }},
		{"connect", func(cli.UI) (cli.Command, error) { return connect.New(), nil }},
		{"connect ca", func(cli.UI) (cli.Command, error) { return ca.New(), nil }},
		{"connect ca get-config", func(ui cli.UI) (cli.Command, error) { return caget.New(ui), nil }},
		{"connect ca set-config", func(ui cli.UI) (cli.Command, error) { return caset.New(ui), nil }},
		{"connect proxy", func(ui cli.UI) (cli.Command, error) { return proxy.New(ui, MakeShutdownCh()), nil }},
		{"connect envoy", func(ui cli.UI) (cli.Command, error) { return envoy.New(ui), nil }},
		{"connect envoy pipe-bootstrap", func(ui cli.UI) (cli.Command, error) { return pipebootstrap.New(ui), nil }},
		{"connect expose", func(ui cli.UI) (cli.Command, error) { return expose.New(ui), nil }},
		{"connect redirect-traffic", func(ui cli.UI) (cli.Command, error) { return redirecttraffic.New(ui), nil }},
		{"debug", func(ui cli.UI) (cli.Command, error) { return debug.New(ui), nil }},
		{"event", func(ui cli.UI) (cli.Command, error) { return event.New(ui), nil }},
		{"exec", func(ui cli.UI) (cli.Command, error) { return exec.New(ui, MakeShutdownCh()), nil }},
		{"force-leave", func(ui cli.UI) (cli.Command, error) { return forceleave.New(ui), nil }},
		{"info", func(ui cli.UI) (cli.Command, error) { return info.New(ui), nil }},
		{"intention", func(cli.UI) (cli.Command, error) { return intention.New(), nil }},
		{"intention check", func(ui cli.UI) (cli.Command, error) { return ixncheck.New(ui), nil }},
		{"intention create", func(ui cli.UI) (cli.Command, error) { return ixncreate.New(ui), nil }},
		{"intention delete", func(ui cli.UI) (cli.Command, error) { return ixndelete.New(ui), nil }},
		{"intention get", func(ui cli.UI) (cli.Command, error) { return ixnget.New(ui), nil }},
		{"intention list", func(ui cli.UI) (cli.Command, error) { return ixnlist.New(ui), nil }},
		{"intention match", func(ui cli.UI) (cli.Command, error) { return ixnmatch.New(ui), nil }},
		{"join", func(ui cli.UI) (cli.Command, error) { return join.New(ui), nil }},
		{"keygen", func(ui cli.UI) (cli.Command, error) { return keygen.New(ui), nil }},
		{"keyring", func(ui cli.UI) (cli.Command, error) { return keyring.New(ui), nil }},
		{"kv", func(cli.UI) (cli.Command, error) { return kv.New(), nil }},
		{"kv delete", func(ui cli.UI) (cli.Command, error) { return kvdel.New(ui), nil }},
		{"kv export", func(ui cli.UI) (cli.Command, error) { return kvexp.New(ui), nil }},
		{"kv get", func(ui cli.UI) (cli.Command, error) { return kvget.New(ui), nil }},
		{"kv import", func(ui cli.UI) (cli.Command, error) { return kvimp.New(ui), nil }},
		{"kv put", func(ui cli.UI) (cli.Command, error) { return kvput.New(ui), nil }},
	}
}

// leaveToPeeringEntries returns the entries of the commands from leave to peering.
func leaveToPeeringEntries() []entry {
	return []entry{
		{"leave", func(ui cli.UI) (cli.Command, error) { return leave.New(ui), nil }},
		{"lock", func(ui cli.UI) (cli.Command, error) { return lock.New(ui, MakeShutdownCh()), nil }},
		{"login", func(ui cli.UI) (cli.Command, error) { return login.New(ui), nil }},
		{"logout", func(ui cli.UI) (cli.Command, error) { return logout.New(ui), nil }},
		{"maint", func(ui cli.UI) (cli.Command, error) { return maint.New(ui), nil }},
		{"members", func(ui cli.UI) (cli.Command, error) { return members.New(ui), nil }},
		{"monitor", func(ui cli.UI) (cli.Command, error) { return monitor.New(ui, MakeShutdownCh()), nil }},
		{"namespace", func(cli.UI) (cli.Command, error) { return namespace.New(), nil }},
		{"namespace create", func(ui cli.UI) (cli.Command, error) { return nsupsert.NewCreate(ui), nil }},
		{"namespace delete", func(ui cli.UI) (cli.Command, error) { return nsdelete.New(ui), nil }},
		{"namespace list", func(ui cli.UI) (cli.Command, error) { return nslist.New(ui), nil }},
		{"namespace read", func(ui cli.UI) (cli.Command, error) { return nsread.New(ui), nil }},
		{"namespace update", func(ui cli.UI) (cli.Command, error) { return nsupsert.NewUpdate(ui), nil }},
		{"namespace write", func(ui cli.UI) (cli.Command, error) { return nswrite.New(ui), nil }},
		{"operator", func(cli.UI) (cli.Command, error) { return operator.New(), nil }},
		{"operator autopilot", func(cli.UI) (cli.Command, error) { return operauto.New(), nil }},
		{"operator autopilot get-config", func(ui cli.UI) (cli.Command, error) { return operautoget.New(ui), nil }},
		{"operator autopilot set-config", func(ui cli.UI) (cli.Command, error) { return operautoset.New(ui), nil }},
		{"operator autopilot state", func(ui cli.UI) (cli.Command, error) { return operautostate.New(ui), nil }},
		{"operator raft", func(cli.UI) (cli.Command, error) { return operraft.New(), nil }},
		{"operator raft list-peers", func(ui cli.UI) (cli.Command, error) { return operraftlist.New(ui), nil }},
		{"operator raft remove-peer", func(ui cli.UI) (cli.Command, error) { return operraftremove.New(ui), nil }},
		{"operator raft transfer-leader", func(ui cli.UI) (cli.Command, error) { return transferleader.New(ui), nil }},
		{"operator usage", func(cli.UI) (cli.Command, error) { return usage.New(), nil }},
		{"operator usage instances", func(ui cli.UI) (cli.Command, error) { return instances.New(ui), nil }},
		{"partition", func(cli.UI) (cli.Command, error) { return partition.New(), nil }},
		{"partition create", func(ui cli.UI) (cli.Command, error) { return apupsert.NewCreate(ui), nil }},
		{"partition delete", func(ui cli.UI) (cli.Command, error) { return apdelete.New(ui), nil }},
		{"partition list", func(ui cli.UI) (cli.Command, error) { return aplist.New(ui), nil }},
		{"partition read", func(ui cli.UI) (cli.Command, error) { return apread.New(ui), nil }},
		{"partition update", func(ui cli.UI) (cli.Command, error) { return apupsert.NewUpdate(ui), nil }},
		{"partition write", func(ui cli.UI) (cli.Command, error) { return apwrite.New(ui), nil }},
		{"peering", func(cli.UI) (cli.Command, error) { return peering.New(), nil }},
		{"peering delete", func(ui cli.UI) (cli.Command, error) { return peerdelete.New(ui), nil }},
		{"peering generate-token", func(ui cli.UI) (cli.Command, error) { return peergenerate.New(ui), nil }},
		{"peering establish", func(ui cli.UI) (cli.Command, error) { return peerestablish.New(ui), nil }},
		{"peering list", func(ui cli.UI) (cli.Command, error) { return peerlist.New(ui), nil }},
		{"peering read", func(ui cli.UI) (cli.Command, error) { return peerread.New(ui), nil }},
	}
}

// reloadToWatchEntries returns the entries of the commands from reload to watch.
func reloadToWatchEntries() []entry {
	return []entry{
		{"reload", func(ui cli.UI) (cli.Command, error) { return reload.New(ui), nil }},
		{"rtt", func(ui cli.UI) (cli.Command, error) { return rtt.New(ui), nil }},
		{"services", func(cli.UI) (cli.Command, error) { return services.New(), nil }},
		{"services register", func(ui cli.UI) (cli.Command, error) { return svcsregister.New(ui), nil }},
		{"services deregister", func(ui cli.UI) (cli.Command, error) { return svcsderegister.New(ui), nil }},
		{"services export", func(ui cli.UI) (cli.Command, error) { return svcsexport.New(ui), nil }},
		{"snapshot", func(cli.UI) (cli.Command, error) { return snapshot.New(), nil }},
		{"snapshot agent", func(ui cli.UI) (cli.Command, error) { return snapagent.New(ui, MakeShutdownCh()), nil }},
		{"snapshot inspect", func(ui cli.UI) (cli.Command, error) { return snapinspect.New(ui), nil }},
		{"snapshot restore", func(ui cli.UI) (cli.Command, error) { return snaprestore.New(ui), nil }},
		{"snapshot save", func(ui cli.UI) (cli.Command, error) { return snapsave.New(ui), nil }},
		{"tls", func(cli.UI) (cli.Command, error) { return tls.New(), nil }},
		{"tls ca", func(cli.UI) (cli.Command, error) { return tlsca.New(), nil }},
		{"tls ca create", func(ui cli.UI) (cli.Command, error) { return tlscacreate.New(ui), nil }},
		{"tls cert", func(cli.UI) (cli.Command, error) { return tlscert.New(), nil }},
		{"tls cert create", func(ui cli.UI) (cli.Command, error) { return tlscertcreate.New(ui), nil }},
		{"troubleshoot", func(cli.UI) (cli.Command, error) { return troubleshoot.New(), nil }},
		{"troubleshoot proxy", func(ui cli.UI) (cli.Command, error) { return troubleshootproxy.New(ui), nil }},
		{"troubleshoot upstreams", func(ui cli.UI) (cli.Command, error) { return troubleshootupstreams.New(ui), nil }},
		{"version", func(ui cli.UI) (cli.Command, error) { return version.New(ui), nil }},
		{"watch", func(ui cli.UI) (cli.Command, error) { return watch.New(ui, MakeShutdownCh()), nil }},
	}
}

// registerEnterpriseCommands adds the Enterprise commands to the registry.
//
// TODO(ADR-0013): OpenMiso has no Enterprise commands yet. This function is
// the seam for them.
func registerEnterpriseCommands(_ cli.UI, _ map[string]mcli.CommandFactory) {}

// factory returns a new instance of a subcommand.
type factory func(cli.UI) (cli.Command, error) // semscope: allow(NASA-P10-09) each entry gives the constructor of its command.

// entry holds the name of a command and the factory of the command.
type entry struct {
	name string
	fn   factory
}

// registerCommands adds the factory of each entry to m. The names must be
// unique.
func registerCommands(ui cli.UI, m map[string]mcli.CommandFactory, cmdEntries ...entry) {
	for _, ent := range cmdEntries {
		thisFn := ent.fn
		_, duplicate := m[ent.name]
		assert.That(!duplicate, fmt.Sprintf("duplicate command: %q", ent.name))
		m[ent.name] = func() (mcli.Command, error) {
			return thisFn(ui)
		}
	}
}

// MakeShutdownCh returns a channel that tells the commands to shut down. The
// channel gets a message for each interrupt or SIGTERM signal.
//
// Deprecated: use signal.NotifyContext.
func MakeShutdownCh() <-chan struct{} {
	resultCh := make(chan struct{})
	signalCh := make(chan os.Signal, 4)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		for range signalCh {
			resultCh <- struct{}{}
		}
	}()

	return resultCh
}
