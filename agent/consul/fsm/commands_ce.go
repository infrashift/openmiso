// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package fsm

import (
	"fmt"
	"time"

	"github.com/hashicorp/go-metrics"
	"github.com/hashicorp/go-metrics/prometheus"

	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

// The parts of the FSM metric names and the values of the op label.
const (
	metricFSM            = "fsm"
	metricACL            = "acl"
	metricToken          = "token"
	metricPolicy         = "policy"
	metricBindingRule    = "bindingrule"
	metricAuthMethod     = "authmethod"
	metricSystemMetadata = "system_metadata"
	metricNamespace      = "namespace"
	metricPartition      = "partition"
	metricPeering        = "peering"
	metricConfigEntry    = "config_entry"

	opUpsert = "upsert"
	opDelete = "delete"
	opWrite  = "write"
)

// CommandsSummaries returns the summary metrics of the FSM commands.
func CommandsSummaries() []prometheus.SummaryDefinition {
	return append(catalogCommandSummaries(), aclCommandSummaries()...)
}

// catalogCommandSummaries returns the summary metrics of the catalog, KV,
// session, query, Connect and intention commands.
func catalogCommandSummaries() []prometheus.SummaryDefinition {
	return []prometheus.SummaryDefinition{
		{
			Name: []string{metricFSM, "register"},
			Help: "Measures the time it takes to apply a catalog register operation to the FSM.",
		},
		{
			Name: []string{metricFSM, "deregister"},
			Help: "Measures the time it takes to apply a catalog deregister operation to the FSM.",
		},
		{
			Name: []string{metricFSM, "kvs"},
			Help: "Measures the time it takes to apply the given KV operation to the FSM.",
		},
		{
			Name: []string{metricFSM, "session"},
			Help: "Measures the time it takes to apply the given session operation to the FSM.",
		},
		{
			Name: []string{metricFSM, metricACL},
			Help: "Measures the time it takes to apply the given ACL operation to the FSM.",
		},
		{
			Name: []string{metricFSM, "tombstone"},
			Help: "Measures the time it takes to apply the given tombstone operation to the FSM.",
		},
		{
			Name: []string{metricFSM, "coordinate", "batch-update"},
			Help: "Measures the time it takes to apply the given batch coordinate update to the FSM.",
		},
		{
			Name: []string{metricFSM, "prepared-query"},
			Help: "Measures the time it takes to apply the given prepared query update operation to the FSM.",
		},
		{
			Name: []string{metricFSM, "txn"},
			Help: "Measures the time it takes to apply the given transaction update to the FSM.",
		},
		{
			Name: []string{metricFSM, "autopilot"},
			Help: "Measures the time it takes to apply the given autopilot update to the FSM.",
		},
		{
			Name: []string{metricFSM, "intention"},
			Help: "Measures the time it takes to apply an intention operation to the FSM.",
		},
		{
			Name: []string{metricFSM, "ca"},
			Help: "Measures the time it takes to apply CA configuration operations to the FSM.",
		},
		{
			Name: []string{metricFSM, "ca", "leaf"},
			Help: "Measures the time it takes to apply an operation while signing a leaf certificate.",
		},
	}
}

// aclCommandSummaries returns the summary metrics of the ACL, system metadata
// and peering commands.
func aclCommandSummaries() []prometheus.SummaryDefinition {
	return []prometheus.SummaryDefinition{
		{
			Name: []string{metricFSM, metricACL, metricToken},
			Help: "Measures the time it takes to apply an ACL token operation to the FSM.",
		},
		{
			Name: []string{metricFSM, metricACL, metricPolicy},
			Help: "Measures the time it takes to apply an ACL policy operation to the FSM.",
		},
		{
			Name: []string{metricFSM, metricACL, metricBindingRule},
			Help: "Measures the time it takes to apply an ACL binding rule operation to the FSM.",
		},
		{
			Name: []string{metricFSM, metricACL, metricAuthMethod},
			Help: "Measures the time it takes to apply an ACL authmethod operation to the FSM.",
		},
		{
			Name: []string{metricFSM, metricSystemMetadata},
			Help: "Measures the time it takes to apply a system metadata operation to the FSM.",
		},
		{
			Name: []string{metricFSM, metricPeering},
			Help: "Measures the time it takes to apply a peering operation to the FSM.",
		},
		{
			Name: []string{metricFSM, metricNamespace},
			Help: "Measures the time it takes to apply a namespace operation to the FSM.",
		},
		{
			Name: []string{metricFSM, metricPartition},
			Help: "Measures the time it takes to apply a partition operation to the FSM.",
		},
		// TODO(kit): We make the config-entry fsm summaries from the request. We can
		//  declare them statically when we know all of the names, but this patch does not do it.
		//  We know the config-entries, so we must add these in the future.
		// {
		// 	Name:        []string{metricFSM, metricConfigEntry, req.Entry.GetKind()},
		// 	Help:        "",
		// },
	}
}

// commandTable returns the command for each message type. A map literal
// cannot have the same key two times, so each message type has one command.
func commandTable() map[structs.MessageType]unboundCommand {
	return map[structs.MessageType]unboundCommand{
		structs.RegisterRequestType:   (*FSM).applyRegister,
		structs.DeregisterRequestType: (*FSM).applyDeregister,
		structs.KVSRequestType:        (*FSM).applyKVSOperation,
		structs.SessionRequestType:    (*FSM).applySessionOperation,
		// Deprecated (ACL-Legacy-Compat): only the v1 ACL compatibility needs this.
		structs.DeprecatedACLRequestType:        (*FSM).deprecatedApplyACLOperation,
		structs.TombstoneRequestType:            (*FSM).applyTombstoneOperation,
		structs.CoordinateBatchUpdateType:       (*FSM).applyCoordinateBatchUpdate,
		structs.PreparedQueryRequestType:        (*FSM).applyPreparedQueryOperation,
		structs.TxnRequestType:                  (*FSM).applyTxn,
		structs.AutopilotRequestType:            (*FSM).applyAutopilotUpdate,
		structs.IntentionRequestType:            (*FSM).applyIntentionOperation,
		structs.ConnectCARequestType:            (*FSM).applyConnectCAOperation,
		structs.ACLTokenSetRequestType:          (*FSM).applyACLTokenSetOperation,
		structs.ACLTokenDeleteRequestType:       (*FSM).applyACLTokenDeleteOperation,
		structs.ACLBootstrapRequestType:         (*FSM).applyACLTokenBootstrap,
		structs.ACLPolicySetRequestType:         (*FSM).applyACLPolicySetOperation,
		structs.ACLPolicyDeleteRequestType:      (*FSM).applyACLPolicyDeleteOperation,
		structs.ConnectCALeafRequestType:        (*FSM).applyConnectCALeafOperation,
		structs.ConfigEntryRequestType:          (*FSM).applyConfigEntryOperation,
		structs.ACLRoleSetRequestType:           (*FSM).applyACLRoleSetOperation,
		structs.ACLRoleDeleteRequestType:        (*FSM).applyACLRoleDeleteOperation,
		structs.ACLBindingRuleSetRequestType:    (*FSM).applyACLBindingRuleSetOperation,
		structs.ACLBindingRuleDeleteRequestType: (*FSM).applyACLBindingRuleDeleteOperation,
		structs.ACLAuthMethodSetRequestType:     (*FSM).applyACLAuthMethodSetOperation,
		structs.ACLAuthMethodDeleteRequestType:  (*FSM).applyACLAuthMethodDeleteOperation,
		structs.FederationStateRequestType:      (*FSM).applyFederationStateOperation,
		structs.SystemMetadataRequestType:       (*FSM).applySystemMetadataOperation,
		structs.PeeringWriteType:                (*FSM).applyPeeringWrite,
		structs.PeeringDeleteType:               (*FSM).applyPeeringDelete,
		structs.PeeringTerminateByIDType:        (*FSM).applyPeeringTerminate,
		structs.PeeringTrustBundleWriteType:     (*FSM).applyPeeringTrustBundleWrite,
		structs.PeeringTrustBundleDeleteType:    (*FSM).applyPeeringTrustBundleDelete,
		structs.PeeringSecretsWriteType:         (*FSM).applyPeeringSecretsWrite,
		structs.UpdateVirtualIPRequestType:      (*FSM).applyManualVirtualIPs,
		structs.NamespaceUpsertRequestType:      (*FSM).applyNamespaceUpsert,
		structs.NamespaceDeleteRequestType:      (*FSM).applyNamespaceDelete,
		structs.PartitionUpsertRequestType:      (*FSM).applyPartitionUpsert,
		structs.PartitionDeleteRequestType:      (*FSM).applyPartitionDelete,
	}
}

// applyPartitionUpsert adds or replaces a partition (ADR-0025).
func (c *FSM) applyPartitionUpsert(buf []byte, index uint64) interface{} {
	var req structs.PartitionUpsertRequest
	c.mustDecode(structs.Decode(buf, &req), "partition upsert request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricPartition}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opUpsert}})
	return c.state.PartitionSet(index, &req.Partition)
}

// applyPartitionDelete removes a partition (ADR-0025).
func (c *FSM) applyPartitionDelete(buf []byte, index uint64) interface{} {
	var req structs.PartitionDeleteRequest
	c.mustDecode(structs.Decode(buf, &req), "partition delete request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricPartition}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opDelete}})
	return c.state.PartitionDelete(index, req.Name)
}

// applyNamespaceUpsert adds or replaces a namespace (ADR-0024).
func (c *FSM) applyNamespaceUpsert(buf []byte, index uint64) interface{} {
	var req structs.NamespaceUpsertRequest
	c.mustDecode(structs.Decode(buf, &req), "namespace upsert request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricNamespace}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opUpsert}})
	return c.state.NamespaceSet(index, &req.Namespace)
}

// applyNamespaceDelete removes a namespace (ADR-0024).
func (c *FSM) applyNamespaceDelete(buf []byte, index uint64) interface{} {
	var req structs.NamespaceDeleteRequest
	c.mustDecode(structs.Decode(buf, &req), "namespace delete request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricNamespace}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opDelete}})
	return c.state.NamespaceDelete(index, req.Partition, req.Name)
}

func (c *FSM) applyRegister(buf []byte, index uint64) interface{} {
	defer metrics.MeasureSince([]string{metricFSM, "register"}, time.Now())
	var req structs.RegisterRequest
	c.mustDecode(structs.Decode(buf, &req), "request")

	// Apply all updates in a single transaction
	if err := c.state.EnsureRegistration(index, &req); err != nil {
		c.logger.Warn("EnsureRegistration failed", "error", err)
		return err
	}
	return nil
}

func (c *FSM) applyDeregister(buf []byte, index uint64) interface{} {
	defer metrics.MeasureSince([]string{metricFSM, "deregister"}, time.Now())
	var req structs.DeregisterRequest
	c.mustDecode(structs.Decode(buf, &req), "request")

	// Either remove the service entry or the whole node. The precedence
	// here is also baked into vetDeregisterWithACL() in acl.go, so if you
	// make changes here, be sure to also adjust the code over there.
	switch {
	case req.ServiceID != "":
		if err := c.state.DeleteService(index, req.Node, req.ServiceID, &req.EnterpriseMeta, req.PeerName); err != nil {
			c.logger.Warn("DeleteNodeService failed", "error", err)
			return err
		}
	case req.CheckID != "":
		if err := c.state.DeleteCheck(index, req.Node, req.CheckID, &req.EnterpriseMeta, req.PeerName); err != nil {
			c.logger.Warn("DeleteNodeCheck failed", "error", err)
			return err
		}
	default:
		if err := c.state.DeleteNode(index, req.Node, &req.EnterpriseMeta, req.PeerName); err != nil {
			c.logger.Warn("DeleteNode failed", "error", err)
			return err
		}
	}
	return nil
}

func (c *FSM) applyKVSOperation(buf []byte, index uint64) interface{} {
	var req structs.KVSRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, "kvs"}, time.Now(),
		[]metrics.Label{{Name: "op", Value: string(req.Op)}})
	switch req.Op {
	case api.KVSet:
		return c.state.KVSSet(index, &req.DirEnt)
	case api.KVDelete:
		return c.state.KVSDelete(index, req.DirEnt.Key, &req.DirEnt.EnterpriseMeta)
	case api.KVDeleteCAS:
		act, err := c.state.KVSDeleteCAS(index, req.DirEnt.ModifyIndex, req.DirEnt.Key, &req.DirEnt.EnterpriseMeta)
		if err != nil {
			return err
		}
		return act
	case api.KVDeleteTree:
		return c.state.KVSDeleteTree(index, req.DirEnt.Key, &req.DirEnt.EnterpriseMeta)
	case api.KVCAS:
		act, err := c.state.KVSSetCAS(index, &req.DirEnt)
		if err != nil {
			return err
		}
		return act
	case api.KVLock:
		act, err := c.state.KVSLock(index, &req.DirEnt)
		if err != nil {
			return err
		}
		return act
	case api.KVUnlock:
		act, err := c.state.KVSUnlock(index, &req.DirEnt)
		if err != nil {
			return err
		}
		return act
	default:
		err := fmt.Errorf("invalid KVS operation '%s'", req.Op)
		c.logger.Warn("Invalid KVS operation", "operation", req.Op)
		return err
	}
}

func (c *FSM) applySessionOperation(buf []byte, index uint64) interface{} {
	var req structs.SessionRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, "session"}, time.Now(),
		[]metrics.Label{{Name: "op", Value: string(req.Op)}})
	switch req.Op {
	case structs.SessionCreate:
		if err := c.state.SessionCreate(index, &req.Session); err != nil {
			return err
		}
		return req.Session.ID
	case structs.SessionDestroy:
		return c.state.SessionDestroy(index, req.Session.ID, &req.Session.EnterpriseMeta)
	default:
		c.logger.Warn("Invalid Session operation", "operation", req.Op)
		return fmt.Errorf("invalid Session operation '%s'", req.Op)
	}
}

func (c *FSM) deprecatedApplyACLOperation(_ []byte, _ uint64) interface{} {
	return fmt.Errorf("legacy ACL command has been removed with the legacy ACL system")
}

func (c *FSM) applyTombstoneOperation(buf []byte, index uint64) interface{} {
	var req structs.TombstoneRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, "tombstone"}, time.Now(),
		[]metrics.Label{{Name: "op", Value: string(req.Op)}})
	switch req.Op {
	case structs.TombstoneReap:
		return c.state.ReapTombstones(index, req.ReapIndex)
	default:
		c.logger.Warn("Invalid Tombstone operation", "operation", req.Op)
		return fmt.Errorf("invalid Tombstone operation '%s'", req.Op)
	}
}

// applyCoordinateBatchUpdate processes a batch of coordinate updates and applies
// them in a single transaction of the state store. This interface is not 1:1 with
// the outer update interface of the coordinate endpoint. So it has a single
// purpose and does not use an opcode.
func (c *FSM) applyCoordinateBatchUpdate(buf []byte, index uint64) interface{} {
	var updates structs.Coordinates
	c.mustDecode(structs.Decode(buf, &updates), "batch updates")
	defer metrics.MeasureSince([]string{metricFSM, "coordinate", "batch-update"}, time.Now())
	if err := c.state.CoordinateBatchUpdate(index, updates); err != nil {
		return err
	}
	return nil
}

// applyPreparedQueryOperation applies the given prepared query operation to the
// state store.
func (c *FSM) applyPreparedQueryOperation(buf []byte, index uint64) interface{} {
	var req structs.PreparedQueryRequest
	c.mustDecode(structs.Decode(buf, &req), "request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, "prepared-query"}, time.Now(),
		[]metrics.Label{{Name: "op", Value: string(req.Op)}})
	switch req.Op {
	case structs.PreparedQueryCreate, structs.PreparedQueryUpdate:
		return c.state.PreparedQuerySet(index, req.Query)
	case structs.PreparedQueryDelete:
		return c.state.PreparedQueryDelete(index, req.Query.ID)
	default:
		c.logger.Warn("Invalid PreparedQuery operation", "operation", req.Op)
		return fmt.Errorf("invalid PreparedQuery operation '%s'", req.Op)
	}
}

func (c *FSM) applyTxn(buf []byte, index uint64) interface{} {
	var req structs.TxnRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSince([]string{metricFSM, "txn"}, time.Now())
	results, errors := c.state.TxnRW(index, req.Ops)
	return structs.TxnResponse{
		Results: results,
		Errors:  errors,
	}
}

func (c *FSM) applyAutopilotUpdate(buf []byte, index uint64) interface{} {
	var req structs.AutopilotSetConfigRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSince([]string{metricFSM, "autopilot"}, time.Now())

	if req.CAS {
		act, err := c.state.AutopilotCASConfig(index, req.Config.ModifyIndex, &req.Config)
		if err != nil {
			return err
		}
		return act
	}
	return c.state.AutopilotSetConfig(index, &req.Config)
}

// applyIntentionOperation applies the given intention operation to the state store.
func (c *FSM) applyIntentionOperation(buf []byte, index uint64) interface{} {
	var req structs.IntentionRequest
	c.mustDecode(structs.Decode(buf, &req), "request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, "intention"}, time.Now(),
		[]metrics.Label{{Name: "op", Value: string(req.Op)}})

	// The server stores intentions only in service-intentions config
	// entries, so each intention operation must give the change to an entry.
	if req.Mutation == nil {
		c.logger.Warn("intention operation has no mutation", "operation", req.Op)
		return fmt.Errorf("intention operation %q has no mutation", req.Op)
	}
	return c.state.IntentionMutation(index, req.Op, req.Mutation)
}

// applyConnectCAOperation applies the given CA operation to the state store.
func (c *FSM) applyConnectCAOperation(buf []byte, index uint64) interface{} {
	var req structs.CARequest
	c.mustDecode(structs.Decode(buf, &req), "request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, "ca"}, time.Now(),
		[]metrics.Label{{Name: "op", Value: string(req.Op)}})

	result := ApplyConnectCAOperationFromRequest(c.state, &req, index)
	if err, ok := result.(error); ok && err != nil {
		c.logger.Warn("Failed to apply CA operation", "operation", req.Op)
	}
	return result
}

// ApplyConnectCAOperationFromRequest applies a CA operation to the state store
// and gives the apply result.
func ApplyConnectCAOperationFromRequest(store *state.Store, req *structs.CARequest, index uint64) interface{} {
	switch req.Op {
	case structs.CAOpSetConfig:
		if req.Config.ModifyIndex != 0 {
			return casResult(store.CACheckAndSetConfig(index, req.Config.ModifyIndex, req.Config))
		}
		return store.CASetConfig(index, req.Config)
	case structs.CAOpSetRoots:
		return casResult(store.CARootSetCAS(index, req.Index, req.Roots))
	case structs.CAOpSetProviderState:
		return casResult(store.CASetProviderState(index, req.ProviderState))
	case structs.CAOpDeleteProviderState:
		if err := store.CADeleteProviderState(index, req.ProviderState.ID); err != nil {
			return err
		}
		return true
	case structs.CAOpSetRootsAndConfig:
		act, err := store.CARootSetCAS(index, req.Index, req.Roots)
		if err != nil || !act {
			return casResult(act, err)
		}
		return casResult(store.CACheckAndSetConfig(index, req.Config.ModifyIndex, req.Config))
	case structs.CAOpIncrementProviderSerialNumber:
		sn, err := store.CAIncrementProviderSerialNumber(index)
		if err != nil {
			return err
		}
		return sn
	default:
		return fmt.Errorf("invalid CA operation '%s'", req.Op)
	}
}

// casResult gives the apply result of a check-and-set write: the error if the
// write failed, or the result of the check.
func casResult(act bool, err error) interface{} {
	if err != nil {
		return err
	}
	return act
}

// applyConnectCALeafOperation applies an operation when the CA signs a leaf certificate.
func (c *FSM) applyConnectCALeafOperation(buf []byte, index uint64) interface{} {
	var req structs.CALeafRequest
	c.mustDecode(structs.Decode(buf, &req), "request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, "ca", "leaf"}, time.Now(),
		[]metrics.Label{{Name: "op", Value: string(req.Op)}})
	switch req.Op {
	case structs.CALeafOpIncrementIndex:
		// Use current index as the new value as well as the value to write at.
		if err := c.state.CALeafSetIndex(index, index); err != nil {
			return err
		}
		return index
	default:
		c.logger.Warn("Invalid CA Leaf operation", "operation", req.Op)
		return fmt.Errorf("invalid CA operation '%s'", req.Op)
	}
}

func (c *FSM) applyACLTokenSetOperation(buf []byte, index uint64) interface{} {
	var req structs.ACLTokenBatchSetRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricACL, metricToken}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opUpsert}})

	opts := state.ACLTokenSetOptions{
		CAS:                          req.CAS,
		AllowMissingPolicyAndRoleIDs: req.AllowMissingLinks,
		ProhibitUnprivileged:         req.ProhibitUnprivileged,
		FromReplication:              req.FromReplication,
	}
	return c.state.ACLTokenBatchSet(index, req.Tokens, opts)
}

func (c *FSM) applyACLTokenDeleteOperation(buf []byte, index uint64) interface{} {
	var req structs.ACLTokenBatchDeleteRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricACL, metricToken}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opDelete}})

	return c.state.ACLTokenBatchDelete(index, req.TokenIDs)
}

func (c *FSM) applyACLTokenBootstrap(buf []byte, index uint64) interface{} {
	var req structs.ACLTokenBootstrapRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricACL, metricToken}, time.Now(),
		[]metrics.Label{{Name: "op", Value: "bootstrap"}})
	return c.state.ACLBootstrap(index, req.ResetIndex, &req.Token)
}

func (c *FSM) applyACLPolicySetOperation(buf []byte, index uint64) interface{} {
	var req structs.ACLPolicyBatchSetRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricACL, metricPolicy}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opUpsert}})

	return c.state.ACLPolicyBatchSet(index, req.Policies)
}

func (c *FSM) applyACLPolicyDeleteOperation(buf []byte, index uint64) interface{} {
	var req structs.ACLPolicyBatchDeleteRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricACL, metricPolicy}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opDelete}})

	return c.state.ACLPolicyBatchDelete(index, req.PolicyIDs)
}

func (c *FSM) applyConfigEntryOperation(buf []byte, index uint64) interface{} {
	req := structs.ConfigEntryRequest{
		Entry: &structs.ProxyConfigEntry{},
	}
	c.mustDecode(structs.Decode(buf, &req), "request")

	switch req.Op {
	case structs.ConfigEntryUpsertCAS:
		defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricConfigEntry, req.Entry.GetKind()}, time.Now(),
			[]metrics.Label{{Name: "op", Value: opUpsert}})
		updated, err := c.state.EnsureConfigEntryCAS(index, req.Entry.GetRaftIndex().ModifyIndex, req.Entry)
		if err != nil {
			return err
		}
		return updated
	case structs.ConfigEntryUpsert:
		defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricConfigEntry, req.Entry.GetKind()}, time.Now(),
			[]metrics.Label{{Name: "op", Value: opUpsert}})
		if err := c.state.EnsureConfigEntry(index, req.Entry); err != nil {
			return err
		}
		return true
	case structs.ConfigEntryUpsertWithStatusCAS:
		defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricConfigEntry, req.Entry.GetKind()}, time.Now(),
			[]metrics.Label{{Name: "op", Value: "upsert_with_status"}})
		updated, err := c.state.EnsureConfigEntryWithStatusCAS(index, req.Entry.GetRaftIndex().ModifyIndex, req.Entry)
		if err != nil {
			return err
		}
		return updated
	case structs.ConfigEntryDeleteCAS:
		defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricConfigEntry, req.Entry.GetKind()}, time.Now(),
			[]metrics.Label{{Name: "op", Value: opDelete}})
		deleted, err := c.state.DeleteConfigEntryCAS(index, req.Entry.GetRaftIndex().ModifyIndex, req.Entry)
		if err != nil {
			return err
		}
		return deleted
	case structs.ConfigEntryDelete:
		defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricConfigEntry, req.Entry.GetKind()}, time.Now(),
			[]metrics.Label{{Name: "op", Value: opDelete}})
		return c.state.DeleteConfigEntry(index, req.Entry.GetKind(), req.Entry.GetName(), req.Entry.GetEnterpriseMeta())
	default:
		return fmt.Errorf("invalid config entry operation type: %v", req.Op)
	}
}

func (c *FSM) applyACLRoleSetOperation(buf []byte, index uint64) interface{} {
	var req structs.ACLRoleBatchSetRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricACL, "role"}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opUpsert}})

	return c.state.ACLRoleBatchSet(index, req.Roles, req.AllowMissingLinks)
}

func (c *FSM) applyACLRoleDeleteOperation(buf []byte, index uint64) interface{} {
	var req structs.ACLRoleBatchDeleteRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricACL, "role"}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opDelete}})

	return c.state.ACLRoleBatchDelete(index, req.RoleIDs)
}

func (c *FSM) applyACLBindingRuleSetOperation(buf []byte, index uint64) interface{} {
	var req structs.ACLBindingRuleBatchSetRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricACL, metricBindingRule}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opUpsert}})

	return c.state.ACLBindingRuleBatchSet(index, req.BindingRules)
}

func (c *FSM) applyACLBindingRuleDeleteOperation(buf []byte, index uint64) interface{} {
	var req structs.ACLBindingRuleBatchDeleteRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricACL, metricBindingRule}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opDelete}})

	return c.state.ACLBindingRuleBatchDelete(index, req.BindingRuleIDs)
}

func (c *FSM) applyACLAuthMethodSetOperation(buf []byte, index uint64) interface{} {
	var req structs.ACLAuthMethodBatchSetRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricACL, metricAuthMethod}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opUpsert}})

	return c.state.ACLAuthMethodBatchSet(index, req.AuthMethods)
}

func (c *FSM) applyACLAuthMethodDeleteOperation(buf []byte, index uint64) interface{} {
	var req structs.ACLAuthMethodBatchDeleteRequest
	c.mustDecode(structs.Decode(buf, &req), "request")
	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricACL, metricAuthMethod}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opDelete}})

	return c.state.ACLAuthMethodBatchDelete(index, req.AuthMethodNames, &req.EnterpriseMeta)
}

func (c *FSM) applyFederationStateOperation(buf []byte, index uint64) interface{} {
	var req structs.FederationStateRequest
	c.mustDecode(structs.Decode(buf, &req), "request")

	switch req.Op {
	case structs.FederationStateUpsert:
		defer metrics.MeasureSinceWithLabels([]string{metricFSM, "federation_state", req.State.Datacenter}, time.Now(),
			[]metrics.Label{{Name: "op", Value: opUpsert}})
		if err := c.state.FederationStateSet(index, req.State); err != nil {
			return err
		}
		return true
	case structs.FederationStateDelete:
		defer metrics.MeasureSinceWithLabels([]string{metricFSM, "federation_state", req.State.Datacenter}, time.Now(),
			[]metrics.Label{{Name: "op", Value: opDelete}})
		return c.state.FederationStateDelete(index, req.State.Datacenter)
	default:
		return fmt.Errorf("invalid federation state operation type: %v", req.Op)
	}
}

func (c *FSM) applySystemMetadataOperation(buf []byte, index uint64) interface{} {
	var req structs.SystemMetadataRequest
	c.mustDecode(structs.Decode(buf, &req), "request")

	switch req.Op {
	case structs.SystemMetadataUpsert:
		defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricSystemMetadata}, time.Now(),
			[]metrics.Label{{Name: "op", Value: opUpsert}})
		if err := c.state.SystemMetadataSet(index, req.Entry); err != nil {
			return err
		}
		return true
	case structs.SystemMetadataDelete:
		defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricSystemMetadata}, time.Now(),
			[]metrics.Label{{Name: "op", Value: opDelete}})
		return c.state.SystemMetadataDelete(index, req.Entry)
	default:
		return fmt.Errorf("invalid system metadata operation type: %v", req.Op)
	}
}

func (c *FSM) applyPeeringWrite(buf []byte, index uint64) interface{} {
	var req pbpeering.PeeringWriteRequest
	c.mustDecode(structs.DecodeProto(buf, &req), "peering write request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricPeering}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opWrite}})

	return c.state.PeeringWrite(index, &req)
}

func (c *FSM) applyPeeringDelete(buf []byte, index uint64) interface{} {
	var req pbpeering.PeeringDeleteRequest
	c.mustDecode(structs.DecodeProto(buf, &req), "peering delete request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricPeering}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opDelete}})

	q := state.Query{
		Value:          req.Name,
		EnterpriseMeta: *structs.NodeEnterpriseMetaInPartition(req.Partition),
	}
	return c.state.PeeringDelete(index, q)
}

func (c *FSM) applyPeeringSecretsWrite(buf []byte, index uint64) interface{} {
	var req pbpeering.SecretsWriteRequest
	c.mustDecode(structs.DecodeProto(buf, &req), "peering secrets write request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, "peering_secrets"}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opWrite}})

	return c.state.PeeringSecretsWrite(index, &req)
}

func (c *FSM) applyPeeringTerminate(buf []byte, index uint64) interface{} {
	var req pbpeering.PeeringTerminateByIDRequest
	c.mustDecode(structs.DecodeProto(buf, &req), "peering delete request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, metricPeering}, time.Now(),
		[]metrics.Label{{Name: "op", Value: "terminate"}})

	return c.state.PeeringTerminateByID(index, req.ID)
}

func (c *FSM) applyPeeringTrustBundleWrite(buf []byte, index uint64) interface{} {
	var req pbpeering.PeeringTrustBundleWriteRequest
	c.mustDecode(structs.DecodeProto(buf, &req), "peering trust bundle write request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, "peering_trust_bundle"}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opWrite}})

	return c.state.PeeringTrustBundleWrite(index, req.PeeringTrustBundle)
}

func (c *FSM) applyPeeringTrustBundleDelete(buf []byte, index uint64) interface{} {
	var req pbpeering.PeeringTrustBundleDeleteRequest
	c.mustDecode(structs.DecodeProto(buf, &req), "peering trust bundle delete request")

	defer metrics.MeasureSinceWithLabels([]string{metricFSM, "peering_trust_bundle"}, time.Now(),
		[]metrics.Label{{Name: "op", Value: opDelete}})

	q := state.Query{
		Value:          req.Name,
		EnterpriseMeta: *structs.NodeEnterpriseMetaInPartition(req.Partition),
	}
	return c.state.PeeringTrustBundleDelete(index, q)
}

func (c *FSM) applyManualVirtualIPs(buf []byte, index uint64) interface{} {
	var req state.ServiceVirtualIP
	c.mustDecode(structs.Decode(buf, &req), "request")

	found, unassignedFrom, err := c.state.AssignManualServiceVIPs(index, req.Service, req.ManualIPs)
	if err != nil {
		c.logger.Warn("AssignManualVirtualIPs failed", "error", err)
		return err
	}
	return structs.AssignServiceManualVIPsResponse{
		Found:          found,
		UnassignedFrom: unassignedFrom,
	}
}

// mustDecode stops the FSM if a Raft log entry did not decode. Each server
// applies the same log, so a log entry that does not decode is a fault of the
// program. If the FSM continues, its state is different from the state of the
// other servers.
func (c *FSM) mustDecode(err error, what string) {
	if err != nil {
		c.logger.Error("failed to decode the Raft log entry", "entry", what, "error", err)
	}
	assert.That(err == nil, "each Raft log entry decodes")
}
