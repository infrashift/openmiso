// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfgglue

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/go-bexpr"
	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/watch"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/agent/structs/aclfilter"
	"github.com/infrashift/openmiso/logging"
)

// ServerHealthBlocking is a workaround for a bug of the stream backend with
// ACLs. Each change of an exported-services config entry is an ACL change.
// For example:
//   - No service has an export.
//   - A proxy starts an upstream watch of service X.
//   - The stream backend removes the data of service X, because X has no export.
//   - Then service X gets an export.
//
// Then the stream backend does not refresh its data. It does not send the
// events from before the export again. So the watches never see service X.
//
// A refresh of the stream can cause a large burst of fetches. A change of the
// exports can make all the watches of the partition fetch again. So OpenMiso
// does not refresh the stream. Agentless proxies use this local query that
// blocks.
//
// With an agent, proxycfg sets `req.Source.Node`, so the `streamingEnabled`
// check fails and the stream is not used. So the agents have the same bug in
// theory, but their mesh health watches do not show it.
func ServerHealthBlocking(deps ServerDataSourceDeps, remoteSource proxycfg.Health) *serverHealthBlocking {
	return &serverHealthBlocking{deps, remoteSource, 5 * time.Minute}
}

type serverHealthBlocking struct {
	deps         ServerDataSourceDeps
	remoteSource proxycfg.Health
	watchTimeout time.Duration
}

// `Notify` is almost a copy of the function in `agent/consul/health_endpoint.go`.
// It has no query features that the mesh does not use.
func (h *serverHealthBlocking) Notify(ctx context.Context, args *structs.ServiceSpecificRequest, correlationID string, ch chan<- proxycfg.UpdateEvent) error {
	if args.Datacenter != h.deps.Datacenter {
		return h.remoteSource.Notify(ctx, remoteHealthRequest(args), correlationID, ch)
	}

	if args.ServiceName == "" {
		return fmt.Errorf("must provide service name")
	}
	if args.PartitionOrDefault() == acl.WildcardName {
		return fmt.Errorf("wildcards are not allowed in the partition field")
	}

	filter, err := bexpr.CreateFilter(args.Filter, nil, structs.CheckServiceNode{})
	if err != nil {
		return err
	}

	q := &healthQuery{h: h, args: args, filter: filter, correlationID: correlationID, logCtx: ctx}
	return watch.ServerLocalNotify(ctx, correlationID, h.deps.GetStore, q.run,
		dispatchBlockingQueryUpdate[*structs.IndexedCheckServiceNodes](ch))
}

// healthQuery is one health query of serverHealthBlocking that blocks.
type healthQuery struct {
	h             *serverHealthBlocking
	args          *structs.ServiceSpecificRequest
	filter        *bexpr.Filter
	correlationID string
	// logCtx is the context of the watch, for the trace lines of run.
	logCtx context.Context
	// hadResults tells if the last run sent results. Only the goroutine of
	// the watch reads and writes it.
	hadResults bool
}

// run does one run of the query on the state store.
func (q *healthQuery) run(ws memdb.WatchSet, store Store) (uint64, *structs.IndexedCheckServiceNodes, error) {
	// A change of the service exports does not fire the watch. The timeout
	// makes the query run again, so that it sees the change.
	timeoutCh := make(chan struct{})
	time.AfterFunc(q.h.watchTimeout, func() {
		close(timeoutCh)
	})
	ws.Add(timeoutCh)

	args := q.args
	aclCtx := acl.AuthorizerContext{Peer: args.PeerName}
	authz, err := q.h.deps.ACLResolver.ResolveTokenAndDefaultMeta(args.Token, &args.EnterpriseMeta, &aclCtx)
	if err != nil {
		return 0, nil, err
	}
	// A connect or ingress query needs read access to the service of the
	// proxies.
	if (args.Connect || args.Ingress) && authz.ServiceRead(args.ServiceName, &aclCtx) != acl.Allow {
		return q.denied()
	}

	reply := structs.IndexedCheckServiceNodes{}
	reply.Index, reply.Nodes, err = serviceNodesFor(ws, store, args)
	if err != nil {
		return 0, nil, err
	}
	raw, err := q.filter.Execute(reply.Nodes)
	if err != nil {
		return 0, nil, err
	}
	nodes, ok := raw.(structs.CheckServiceNodes)
	if !ok {
		return 0, nil, fmt.Errorf("unexpected type of the filtered nodes: %T", raw)
	}
	reply.Nodes = nodes

	// The ACL filter comes after the bexpr filter of the user. Then
	// QueryMeta.ResultsFilteredByACLs does not count the results that the
	// bexpr filter removes.
	if filterErr := q.h.filterACL(&aclCtx, args.Token, &reply); filterErr != nil {
		return 0, nil, filterErr
	}

	q.hadResults = true
	logging.Trace(q.logCtx, q.h.deps.Logger, "serverHealthBlocking emitting check-service-nodes",
		"serviceName", structs.NewServiceName(args.ServiceName, &args.EnterpriseMeta),
		"correlationID", q.correlationID,
		"connect", args.Connect,
		"ingress", args.Ingress,
		"nodes", len(reply.Nodes),
	)
	return reply.Index, &reply, nil
}

// denied returns the result of a query that the ACLs deny. When the last run
// sent results, a user deleted the token or removed the service export. Then
// the query sends an empty result first. So the proxies clear the old healthy
// nodes, and do not keep them forever.
func (q *healthQuery) denied() (uint64, *structs.IndexedCheckServiceNodes, error) {
	if !q.hadResults {
		return 0, nil, acl.ErrPermissionDenied
	}
	q.hadResults = false
	q.h.deps.Logger.Debug("serverHealthBlocking emitting zero check-service-nodes due to insufficient ACL privileges",
		"serviceName", structs.NewServiceName(q.args.ServiceName, &q.args.EnterpriseMeta),
		"correlationID", q.correlationID,
		"connect", q.args.Connect,
		"ingress", q.args.Ingress,
	)
	return 0, &structs.IndexedCheckServiceNodes{}, watch.ErrorACLResetData
}

// serviceNodesFor returns the service nodes of a connect, an ingress or a
// default health query.
func serviceNodesFor(ws memdb.WatchSet, store Store, args *structs.ServiceSpecificRequest) (uint64, structs.CheckServiceNodes, error) {
	switch {
	case args.Connect:
		return serviceNodesConnect(ws, store, args)
	case args.Ingress:
		return serviceNodesIngress(ws, store, args)
	default:
		return serviceNodesDefault(ws, store, args)
	}
}

func (h *serverHealthBlocking) filterACL(authz *acl.AuthorizerContext, token string, subj *structs.IndexedCheckServiceNodes) error {
	// Get the ACL from the token
	var entMeta acl.EnterpriseMeta
	authorizer, err := h.deps.ACLResolver.ResolveTokenAndDefaultMeta(token, &entMeta, authz)
	if err != nil {
		return err
	}
	aclfilter.New(authorizer, h.deps.Logger).Filter(subj)
	return nil
}

func serviceNodesConnect(ws memdb.WatchSet, s Store, args *structs.ServiceSpecificRequest) (uint64, structs.CheckServiceNodes, error) {
	return s.CheckConnectServiceNodes(ws, args.ServiceName, &args.EnterpriseMeta, args.PeerName)
}

func serviceNodesIngress(ws memdb.WatchSet, s Store, args *structs.ServiceSpecificRequest) (uint64, structs.CheckServiceNodes, error) {
	return s.CheckIngressServiceNodes(ws, args.ServiceName, &args.EnterpriseMeta)
}

func serviceNodesDefault(ws memdb.WatchSet, s Store, args *structs.ServiceSpecificRequest) (uint64, structs.CheckServiceNodes, error) {
	return s.CheckServiceNodes(ws, args.ServiceName, &args.EnterpriseMeta, args.PeerName)
}
