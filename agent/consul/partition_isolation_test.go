// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"maps"
	"testing"

	"github.com/hashicorp/serf/coordinate"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/authmethod/testauth"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
)

// partitionIsolationRules give a token full access in its own partition. The
// rule operator is not here, because it is for all partitions.
const partitionIsolationRules = `
acl: "write"
namespace: "new": policy: "write"
key_prefix: "": policy: "write"
session_prefix: "": policy: "write"
node_prefix: "": policy: "write"
service_prefix: "": {
	policy:     "write"
	intentions: "write"
}
`

// isolationRead reads one table in the partition of entMeta and gives the
// number of objects.
type isolationRead func(entMeta acl.EnterpriseMeta, opts structs.QueryOptions) (int, error)

// isolationWrite writes to one table in the partition of entMeta.
type isolationWrite func(entMeta acl.EnterpriseMeta, opts structs.WriteRequest) error

// newPartitionIsolationFixture gives a server with the same objects in the
// partitions default, p1 and p2, and one token for each partition.
func newPartitionIsolationFixture(t *testing.T) (f *isolationFixture, tokens map[string]string) {
	t.Helper()
	f = newIsolationFixture(t)
	tokens = make(map[string]string)
	for i, name := range []string{"default", "p1", "p2"} {
		if name != "default" {
			_, err := testPartitionApply(f.codec, f.root, structs.PartitionOpUpsert, &structs.Partition{Name: name})
			require.NoError(t, err)
		}
		entMeta := acl.NewEnterpriseMetaWithPartition(name, "")
		fillTestNamespace(t, f.srv, f.codec, f.root, entMeta)
		role := structs.ACLRoleSetRequest{
			Datacenter: "dc1", WriteRequest: structs.WriteRequest{Token: f.root},
			Role: structs.ACLRole{
				Name: "filled", EnterpriseMeta: entMeta,
				ServiceIdentities: structs.ACLServiceIdentities{{ServiceName: "web"}},
			},
		}
		var outRole structs.ACLRole
		require.NoError(t, f.call("ACL.RoleSet", &role, &outRole))
		node := f.srv.config.NodeName
		if name != "default" {
			node = "node-" + name
		}
		require.NoError(t, f.srv.fsm.State().CoordinateBatchUpdate(uint64(10000+i), structs.Coordinates{
			{Node: node, Partition: entMeta.PartitionOrEmpty(), Coord: coordinate.NewCoordinate(coordinate.DefaultConfig())},
		}))
		token, err := upsertTestTokenWithPolicyRulesInEntMeta(f.codec, f.root, "dc1", partitionIsolationRules, &entMeta)
		require.NoError(t, err)
		tokens[name] = token.SecretID
	}
	return f, tokens
}

// TestPartitionIsolation checks each table in a partition: a token of one
// partition cannot read or write the objects of another partition (ADR-0025
// end conditions). TestPeering_Partition checks the peerings.
func TestPartitionIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	f, byHome := newPartitionIsolationFixture(t)
	reads := f.catalogReads()
	maps.Copy(reads, f.aclReads())
	for home, token := range byHome {
		for target := range byHome {
			entMeta := acl.EnterpriseMeta{Partition: target, Namespace: "default"}
			for table, read := range reads {
				t.Run(table+": "+home+" reads "+target, func(t *testing.T) {
					n, err := read(entMeta, structs.QueryOptions{Token: token})
					if home != target {
						deniedOrEmpty(t, err, n, "another partition")
						return
					}
					require.NoError(t, err)
					require.Positive(t, n)
				})
			}
		}
	}
	// The writes in the other partitions are first, because a write in the
	// partition of the token removes a service.
	for home, token := range byHome {
		for target := range byHome {
			if home != target {
				f.checkPartitionWrites(t, home, token, target)
			}
		}
	}
	for home, token := range byHome {
		f.checkPartitionWrites(t, home, token, home)
	}
}

// checkPartitionWrites does each write in the partition target with the token
// of the partition home. Only a write in home is possible.
func (f *isolationFixture) checkPartitionWrites(t *testing.T, home, token, target string) {
	t.Helper()
	writes := f.catalogWrites()
	maps.Copy(writes, f.aclWrites())
	maps.Copy(writes, f.txnWrites())
	entMeta := acl.EnterpriseMeta{Partition: target, Namespace: "default"}
	before := namespaceDataCount(t, f.srv, &entMeta)
	for table, write := range writes {
		t.Run(table+": "+home+" writes "+target, func(t *testing.T) {
			err := write(entMeta, structs.WriteRequest{Token: token})
			if home == target {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, acl.ErrPermissionDenied.Error())
		})
	}
	if home != target {
		require.Equal(t, before, namespaceDataCount(t, f.srv, &entMeta), "the data of %s does not change", target)
	}
}

func (f *isolationFixture) catalogReads() map[string]isolationRead {
	request := func(entMeta acl.EnterpriseMeta, opts structs.QueryOptions) *structs.DCSpecificRequest {
		return &structs.DCSpecificRequest{Datacenter: "dc1", EnterpriseMeta: entMeta, QueryOptions: opts}
	}
	return map[string]isolationRead{
		"nodes": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.IndexedNodes
			err := f.call("Catalog.ListNodes", request(m, o), &out)
			return len(out.Nodes), err
		},
		"services": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.IndexedServices
			err := f.call("Catalog.ListServices", request(m, o), &out)
			return len(out.Services), err
		},
		"checks": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.IndexedHealthChecks
			args := structs.ChecksInStateRequest{Datacenter: "dc1", State: api.HealthAny, EnterpriseMeta: m, QueryOptions: o}
			err := f.call("Health.ChecksInState", &args, &out)
			return len(out.HealthChecks), err
		},
		"node dump": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.IndexedNodeDump
			err := f.call("Internal.NodeDump", request(m, o), &out)
			return len(out.Dump), err
		},
		"service dump": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.IndexedNodesWithGateways
			args := structs.ServiceDumpRequest{Datacenter: "dc1", EnterpriseMeta: m, QueryOptions: o}
			err := f.call("Internal.ServiceDump", &args, &out)
			return len(out.Nodes), err
		},
		"coordinates": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.IndexedCoordinates
			err := f.call("Coordinate.ListNodes", request(m, o), &out)
			return len(out.Coordinates), err
		},
		"sessions": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.IndexedSessions
			err := f.call("Session.List", request(m, o), &out)
			return len(out.Sessions), err
		},
		"kvs": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.IndexedDirEntries
			args := structs.KeyRequest{Datacenter: "dc1", EnterpriseMeta: m, QueryOptions: o}
			err := f.call("KVS.List", &args, &out)
			return len(out.Entries), err
		},
		"config entries": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.IndexedGenericConfigEntries
			args := structs.ConfigEntryListAllRequest{Datacenter: "dc1", Kinds: []string{structs.ServiceDefaults}, EnterpriseMeta: m, QueryOptions: o}
			err := f.call("ConfigEntry.ListAll", &args, &out)
			return len(out.Entries), err
		},
	}
}

func (f *isolationFixture) aclReads() map[string]isolationRead {
	return map[string]isolationRead{
		"tokens": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.ACLTokenListResponse
			args := structs.ACLTokenListRequest{Datacenter: "dc1", IncludeGlobal: true, IncludeLocal: true, EnterpriseMeta: m, QueryOptions: o}
			err := f.call("ACL.TokenList", &args, &out)
			return len(out.Tokens), err
		},
		"policies": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.ACLPolicyListResponse
			args := structs.ACLPolicyListRequest{Datacenter: "dc1", EnterpriseMeta: m, QueryOptions: o}
			err := f.call("ACL.PolicyList", &args, &out)
			return len(out.Policies), err
		},
		"roles": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.ACLRoleListResponse
			args := structs.ACLRoleListRequest{Datacenter: "dc1", EnterpriseMeta: m, QueryOptions: o}
			err := f.call("ACL.RoleList", &args, &out)
			return len(out.Roles), err
		},
		"auth methods": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.ACLAuthMethodListResponse
			args := structs.ACLAuthMethodListRequest{Datacenter: "dc1", EnterpriseMeta: m, QueryOptions: o}
			err := f.call("ACL.AuthMethodList", &args, &out)
			return len(out.AuthMethods), err
		},
		"binding rules": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.ACLBindingRuleListResponse
			args := structs.ACLBindingRuleListRequest{Datacenter: "dc1", EnterpriseMeta: m, QueryOptions: o}
			err := f.call("ACL.BindingRuleList", &args, &out)
			return len(out.BindingRules), err
		},
		"namespaces": func(m acl.EnterpriseMeta, o structs.QueryOptions) (int, error) {
			var out structs.NamespaceListResponse
			args := structs.DCSpecificRequest{Datacenter: "dc1", EnterpriseMeta: m, QueryOptions: o}
			err := f.call("Namespace.List", &args, &out)
			return len(out.Namespaces), err
		},
	}
}

func (f *isolationFixture) catalogWrites() map[string]isolationWrite {
	var ignored struct{}
	var ok bool
	return map[string]isolationWrite{
		"nodes and services": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			return f.call("Catalog.Register", &structs.RegisterRequest{
				Datacenter: "dc1", Node: "node-new", Address: "198.18.0.9", EnterpriseMeta: m, WriteRequest: w,
				Service: &structs.NodeService{ID: "api", Service: "api", Port: 81, EnterpriseMeta: m},
			}, &ignored)
		},
		"checks": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			return f.call("Catalog.Register", &structs.RegisterRequest{
				Datacenter: "dc1", Node: "node-check", Address: "198.18.0.8", EnterpriseMeta: m, WriteRequest: w,
				Check: &structs.HealthCheck{CheckID: "new", Name: "new", EnterpriseMeta: m},
			}, &ignored)
		},
		"coordinates": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			return f.call("Coordinate.Update", &structs.CoordinateUpdateRequest{
				Datacenter: "dc1", Node: "node-new", EnterpriseMeta: m, WriteRequest: w,
				Coord: coordinate.NewCoordinate(coordinate.DefaultConfig()),
			}, &ignored)
		},
		"kvs": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			return f.call("KVS.Apply", &structs.KVSRequest{
				Datacenter: "dc1", Op: api.KVSet, WriteRequest: w,
				DirEnt: structs.DirEntry{Key: "new", Value: []byte("v"), EnterpriseMeta: m},
			}, &ok)
		},
		"config entries": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			return f.call("ConfigEntry.Apply", &structs.ConfigEntryRequest{
				Datacenter: "dc1", WriteRequest: w,
				Entry: &structs.ServiceConfigEntry{Kind: structs.ServiceDefaults, Name: "new", Protocol: "http", EnterpriseMeta: m},
			}, &ok)
		},
		"intentions": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			return f.call("ConfigEntry.Apply", &structs.ConfigEntryRequest{
				Datacenter: "dc1", WriteRequest: w,
				Entry: &structs.ServiceIntentionsConfigEntry{
					Kind: structs.ServiceIntentions, Name: "new", EnterpriseMeta: m,
					Sources: []*structs.SourceIntention{{Name: "api", Action: structs.IntentionActionAllow}},
				},
			}, &ok)
		},
	}
}

// txn applies one operation and gives its first error.
func (f *isolationFixture) txn(op *structs.TxnOp, w structs.WriteRequest) error {
	var out structs.TxnResponse
	err := f.call("Txn.Apply", &structs.TxnRequest{Datacenter: "dc1", WriteRequest: w, Ops: structs.TxnOps{op}}, &out)
	if err == nil && len(out.Errors) > 0 {
		return out.Errors[0]
	}
	return err
}

// txnWrites gives the writes of a transaction. The node of a service and of a
// check is the node that newPartitionIsolationFixture makes.
func (f *isolationFixture) txnWrites() map[string]isolationWrite {
	nodeOf := func(m acl.EnterpriseMeta) string {
		if m.InDefaultPartition() {
			return f.srv.config.NodeName
		}
		return "node-" + m.Partition
	}
	return map[string]isolationWrite{
		"txn kv": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			return f.txn(&structs.TxnOp{KV: &structs.TxnKVOp{Verb: api.KVSet, DirEnt: structs.DirEntry{Key: "txn", EnterpriseMeta: m}}}, w)
		},
		"txn node": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			return f.txn(&structs.TxnOp{Node: &structs.TxnNodeOp{
				Verb: api.NodeSet, Node: structs.Node{Node: "node-txn", Address: "198.18.0.7", Partition: m.Partition},
			}}, w)
		},
		"txn node delete": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			return f.txn(&structs.TxnOp{Node: &structs.TxnNodeOp{
				Verb: api.NodeDelete, Node: structs.Node{Node: "node-missing", Partition: m.Partition},
			}}, w)
		},
		"txn service": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			return f.txn(&structs.TxnOp{Service: &structs.TxnServiceOp{
				Verb: api.ServiceSet, Node: nodeOf(m), Service: structs.NodeService{ID: "txn", Service: "txn", EnterpriseMeta: m},
			}}, w)
		},
		"txn check": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			return f.txn(&structs.TxnOp{Check: &structs.TxnCheckOp{
				Verb: api.CheckSet, Check: structs.HealthCheck{Node: nodeOf(m), CheckID: "txn", Name: "txn", EnterpriseMeta: m},
			}}, w)
		},
		"deregister node": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			var ignored struct{}
			return f.call("Catalog.Deregister", &structs.DeregisterRequest{
				Datacenter: "dc1", Node: "node-missing", EnterpriseMeta: m, WriteRequest: w,
			}, &ignored)
		},
		"deregister service": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			var ignored struct{}
			return f.call("Catalog.Deregister", &structs.DeregisterRequest{
				Datacenter: "dc1", Node: nodeOf(m), ServiceID: "web", EnterpriseMeta: m, WriteRequest: w,
			}, &ignored)
		},
	}
}

func (f *isolationFixture) aclWrites() map[string]isolationWrite {
	return map[string]isolationWrite{
		"tokens": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			var out structs.ACLToken
			args := structs.ACLTokenSetRequest{Datacenter: "dc1", WriteRequest: w}
			args.ACLToken.Description, args.ACLToken.EnterpriseMeta = "new", m
			return f.call("ACL.TokenSet", &args, &out)
		},
		"policies": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			var out structs.ACLPolicy
			return f.call("ACL.PolicySet", &structs.ACLPolicySetRequest{
				Datacenter: "dc1", WriteRequest: w,
				Policy: structs.ACLPolicy{Name: "new", Rules: `key_prefix: "": policy: "read"`, EnterpriseMeta: m},
			}, &out)
		},
		"roles": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			var out structs.ACLRole
			return f.call("ACL.RoleSet", &structs.ACLRoleSetRequest{
				Datacenter: "dc1", WriteRequest: w,
				Role: structs.ACLRole{Name: "new", EnterpriseMeta: m, ServiceIdentities: structs.ACLServiceIdentities{{ServiceName: "web"}}},
			}, &out)
		},
		"auth methods": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			var out structs.ACLAuthMethod
			method := structs.ACLAuthMethod{
				Name: "new", Type: "testing", EnterpriseMeta: m,
				Config: map[string]interface{}{"SessionID": testauth.StartSession()},
			}
			return f.call("ACL.AuthMethodSet", &structs.ACLAuthMethodSetRequest{
				Datacenter: "dc1", WriteRequest: w, AuthMethod: method,
			}, &out)
		},
		"binding rules": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			var out structs.ACLBindingRule
			return f.call("ACL.BindingRuleSet", &structs.ACLBindingRuleSetRequest{
				Datacenter: "dc1", WriteRequest: w,
				BindingRule: structs.ACLBindingRule{AuthMethod: "login", BindType: structs.BindingRuleBindTypeService, BindName: "new", EnterpriseMeta: m},
			}, &out)
		},
		"namespaces": func(m acl.EnterpriseMeta, w structs.WriteRequest) error {
			var out structs.Namespace
			return f.call("Namespace.Apply", &structs.NamespaceApplyRequest{
				Datacenter: "dc1", WriteRequest: w, Op: structs.NamespaceOpUpsert,
				Namespace: structs.Namespace{Name: "new", Partition: m.Partition},
			}, &out)
		},
	}
}
