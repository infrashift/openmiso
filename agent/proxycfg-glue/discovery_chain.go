// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfgglue

import (
	"context"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/cache"
	cachetype "github.com/infrashift/openmiso/agent/cache-types"
	"github.com/infrashift/openmiso/agent/consul/discoverychain"
	"github.com/infrashift/openmiso/agent/consul/watch"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
)

// CacheCompiledDiscoveryChain implements the proxycfg.CompiledDiscoveryChain
// interface. It reads the data from the agent cache.
func CacheCompiledDiscoveryChain(c *cache.Cache) proxycfg.CompiledDiscoveryChain {
	return &cacheProxyDataSource[*structs.DiscoveryChainRequest]{c, cachetype.CompiledDiscoveryChainName}
}

// ServerCompiledDiscoveryChain implements the proxycfg.CompiledDiscoveryChain
// interface. It reads the data from the state store of the server, with a
// query that blocks until the data changes.
//
// For a service in a remote datacenter, it uses remoteSource (for example
// CacheCompiledDiscoveryChain).
func ServerCompiledDiscoveryChain(deps ServerDataSourceDeps, remoteSource proxycfg.CompiledDiscoveryChain) proxycfg.CompiledDiscoveryChain {
	return &serverCompiledDiscoveryChain{deps, remoteSource}
}

type serverCompiledDiscoveryChain struct {
	deps         ServerDataSourceDeps
	remoteSource proxycfg.CompiledDiscoveryChain
}

func (s *serverCompiledDiscoveryChain) Notify(ctx context.Context, req *structs.DiscoveryChainRequest, correlationID string, ch chan<- proxycfg.UpdateEvent) error {
	if req.Datacenter != s.deps.Datacenter {
		return s.remoteSource.Notify(ctx, req, correlationID, ch)
	}

	evalDC := req.EvaluateInDatacenter
	if evalDC == "" {
		evalDC = s.deps.Datacenter
	}

	return watch.ServerLocalNotify(ctx, correlationID, s.deps.GetStore,
		func(ws memdb.WatchSet, store Store) (uint64, *structs.DiscoveryChainResponse, error) {
			// The ACL check and the query use the same partition and namespace.
			entMeta := req.GetEnterpriseMeta()
			var authzContext acl.AuthorizerContext
			authz, err := s.deps.ACLResolver.ResolveTokenAndDefaultMeta(req.Token, entMeta, &authzContext)
			if err != nil {
				return 0, nil, err
			}
			if denyErr := authz.ToAllowAuthorizer().ServiceReadAllowed(req.Name, &authzContext); denyErr != nil {
				// TODO(agentless): the agent cache has a special case for
				// acl.IsErrNotFound. Then it stops the retries after a user deletes an
				// ACL token. Do this in watch.ServerLocalNotify too.
				return 0, nil, denyErr
			}

			compileReq := discoverychain.CompileRequest{
				ServiceName:            req.Name,
				EvaluateInNamespace:    entMeta.NamespaceOrDefault(),
				EvaluateInPartition:    entMeta.PartitionOrDefault(),
				EvaluateInDatacenter:   evalDC,
				OverrideMeshGateway:    req.OverrideMeshGateway,
				OverrideProtocol:       req.OverrideProtocol,
				OverrideConnectTimeout: req.OverrideConnectTimeout,
			}
			index, chain, entries, err := store.ServiceDiscoveryChain(ws, req.Name, entMeta, &compileReq)
			if err != nil {
				return 0, nil, err
			}

			rsp := &structs.DiscoveryChainResponse{
				Chain: chain,
				QueryMeta: structs.QueryMeta{
					Backend: structs.QueryBackendBlocking,
					Index:   index,
				},
			}

			// TODO(boxofrad): Check with @mkeeler that this is the correct thing to do.
			if entries.IsEmpty() {
				return index, rsp, watch.ErrorNotFound
			}
			return index, rsp, nil
		},
		dispatchBlockingQueryUpdate[*structs.DiscoveryChainResponse](ch),
	)
}
