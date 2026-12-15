// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"slices"
	"time"

	testing "github.com/infrashift/openmiso/lib/testinf"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/configentry"
	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/consul/discoverychain"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

func setupTestVariationConfigEntriesAndSnapshot(
	t testing.T,
	variation string,
	enterprise bool,
	upstreams structs.Upstreams,
	additionalEntries ...structs.ConfigEntry,
) []UpdateEvent {
	var (
		dbUpstream = upstreams[0]

		dbUID = NewUpstreamID(&dbUpstream)
	)

	dbChain := setupTestVariationDiscoveryChain(t, variation, enterprise, dbUID.EnterpriseMeta, additionalEntries...)

	nodes := TestUpstreamNodes(t, "db")
	if variation == "register-to-terminating-gateway" {
		for _, node := range nodes {
			node.Service.Kind = structs.ServiceKindTerminatingGateway
		}
	}
	events := []UpdateEvent{
		{
			CorrelationID: "discovery-chain:" + dbUID.String(),
			Result: &structs.DiscoveryChainResponse{
				Chain: dbChain,
			},
		},
		{
			CorrelationID: "upstream-target:" + dbChain.ID() + ":" + dbUID.String(),
			Result: &structs.IndexedCheckServiceNodes{
				Nodes: nodes,
			},
		},
	}

	dbOpts := structs.DiscoveryTargetOpts{
		Service:    dbUID.Name,
		Namespace:  dbUID.NamespaceOrDefault(),
		Partition:  dbUID.PartitionOrDefault(),
		Datacenter: "dc1",
	}
	dbChainID := structs.ChainID(dbOpts)

	c := &eventVariation{t: t, variation: variation, enterprise: enterprise, dbUID: dbUID, dbOpts: dbOpts, dbChainID: dbChainID, events: events}
	known := eventVariations1(c) || eventVariations2(c) || eventVariations3(c) || eventVariations4(c) ||
		eventVariations5(c) || eventVariations6(c) || eventVariations7(c)
	if !known {
		c.events = append(c.events, extraUpdateEvents(t, variation, &dbUID)...)
	}
	events = c.events

	return events
}

func setupTestVariationDiscoveryChain(
	t testing.T,
	variation string,
	enterprise bool,
	entMeta acl.EnterpriseMeta,
	additionalEntries ...structs.ConfigEntry,
) *structs.CompiledDiscoveryChain {
	// Compile a chain.

	c := &chainVariation{variation: variation, enterprise: enterprise, entMeta: entMeta}
	known := chainVariations1(c) || chainVariations2(c) || chainVariations3(c) || chainVariations4(c) ||
		chainVariations5(c) || chainVariations6(c) || chainVariations7(c) || chainVariations8(c)
	if !known {
		e, p := extraDiscoChainConfig(t, variation, entMeta)
		c.entries = append(c.entries, e...)
		c.peers = append(c.peers, p...)
	}
	entries, peers, compileSetup := c.entries, c.peers, c.compileSetup

	if len(additionalEntries) > 0 {
		entries = append(entries, additionalEntries...)
	}

	set := configentry.NewDiscoveryChainSet()

	set.AddEntries(entries...)
	set.AddPeers(peers...)

	return discoverychain.TestCompileConfigEntries(t, "db", entMeta.NamespaceOrDefault(), entMeta.PartitionOrDefault(), "dc1", connect.TestClusterID+".miso", compileSetup, set)
}

// eventVariation holds the inputs and the outputs of the functions that add
// the update events of an upstream test variant.
type eventVariation struct {
	t          testing.T
	variation  string
	enterprise bool
	dbUID      UpstreamID
	dbOpts     structs.DiscoveryTargetOpts
	dbChainID  string
	events     []UpdateEvent
}

// makeChainID returns the chain ID of the db target with the opts merged in.
func (c *eventVariation) makeChainID(opts *structs.DiscoveryTargetOpts) string {
	return structs.ChainID(structs.MergeDiscoveryTargetOpts(c.dbOpts, *opts))
}

// chainVariation holds the inputs and the outputs of the functions that add
// the config entries of a discovery chain test variant.
type chainVariation struct {
	variation    string
	enterprise   bool
	entMeta      acl.EnterpriseMeta
	entries      []structs.ConfigEntry
	peers        []*pbpeering.Peering
	compileSetup func(req *discoverychain.CompileRequest) // semscope: allow(NASA-P10-09) a test variant can change the compile request.
}

// eventVariations1 adds the update events of some test variants to c. It
// returns false for a variant that it does not know.
func eventVariations1(c *eventVariation) bool {
	switch c.variation {
	case "default":
	case "simple-with-overrides":
	case "simple":
	case "external-sni":
	case "failover":
		chainID := c.makeChainID(&structs.DiscoveryTargetOpts{Service: "fail"})
		c.events = append(c.events, UpdateEvent{
			CorrelationID: "upstream-target:" + chainID + ":" + c.dbUID.String(),
			Result: &structs.IndexedCheckServiceNodes{
				Nodes: TestUpstreamNodesAlternate(c.t),
			},
		})
	case "failover-through-remote-gateway-triggered":
		c.events = append(c.events, UpdateEvent{
			CorrelationID: "upstream-target:" + c.dbChainID + ":" + c.dbUID.String(),
			Result: &structs.IndexedCheckServiceNodes{
				Nodes: TestUpstreamNodesInStatus(c.t, "critical"),
			},
		})
		fallthrough
	case "failover-through-remote-gateway":
		chainID := c.makeChainID(&structs.DiscoveryTargetOpts{Datacenter: "dc2"})
		c.events = append(c.events,
			UpdateEvent{
				CorrelationID: "upstream-target:" + chainID + ":" + c.dbUID.String(),
				Result: &structs.IndexedCheckServiceNodes{
					Nodes: TestUpstreamNodesDC2(c.t),
				},
			},
			UpdateEvent{
				CorrelationID: "mesh-gateway:dc2:" + c.dbUID.String(),
				Result: &structs.IndexedCheckServiceNodes{
					Nodes: TestGatewayNodesDC2(c.t),
				},
			},
		)
	default:
		return false
	}
	return true
}

// eventVariations2 adds the update events of some test variants to c. It
// returns false for a variant that it does not know.
func eventVariations2(c *eventVariation) bool {
	switch c.variation {
	case "failover-to-cluster-peer":
		uid := UpstreamID{
			Name:           "db",
			Peer:           "cluster-01",
			EnterpriseMeta: acl.NewEnterpriseMetaWithPartition(c.dbUID.PartitionOrDefault(), ""),
		}
		c.events = append(c.events, UpdateEvent{
			CorrelationID: "peer-trust-bundle:cluster-01",
			Result: &pbpeering.TrustBundleReadResponse{
				Bundle: &pbpeering.PeeringTrustBundle{
					PeerName:          "peer1",
					TrustDomain:       "peer1.domain",
					ExportedPartition: "peer1ap",
					RootPEMs:          []string{"peer1-root-1"},
				},
			},
		})
		if c.enterprise {
			uid.EnterpriseMeta = acl.NewEnterpriseMetaWithPartition(c.dbUID.PartitionOrDefault(), "ns9")
		}
		c.events = append(c.events, UpdateEvent{
			CorrelationID: "upstream-peer:" + uid.String(),
			Result: &structs.IndexedCheckServiceNodes{
				Nodes: structs.CheckServiceNodes{structs.TestCheckNodeServiceWithNameInPeer(c.t, "db", "dc2", "cluster-01", "10.40.1.1", false, uid.EnterpriseMeta)},
			},
		})
	default:
		return false
	}
	return true
}

// eventVariations3 adds the update events of some test variants to c. It
// returns false for a variant that it does not know.
func eventVariations3(c *eventVariation) bool {
	switch c.variation {
	case "redirect-to-cluster-peer":
		c.events = append(c.events, UpdateEvent{
			CorrelationID: "peer-trust-bundle:cluster-01",
			Result: &pbpeering.TrustBundleReadResponse{
				Bundle: &pbpeering.PeeringTrustBundle{
					PeerName:          "peer1",
					TrustDomain:       "peer1.domain",
					ExportedPartition: "peer1ap",
					RootPEMs:          []string{"peer1-root-1"},
				},
			},
		})
		uid := UpstreamID{
			Name: "db",
			Peer: "cluster-01",
		}
		if c.enterprise {
			uid.EnterpriseMeta = acl.NewEnterpriseMetaWithPartition(c.dbUID.PartitionOrDefault(), "ns9")
		}
		c.events = append(c.events, UpdateEvent{
			CorrelationID: "upstream-peer:" + uid.String(),
			Result: &structs.IndexedCheckServiceNodes{
				Nodes: structs.CheckServiceNodes{structs.TestCheckNodeServiceWithNameInPeer(c.t, "db", "dc2", "cluster-01", "10.40.1.1", false, uid.EnterpriseMeta)},
			},
		})
	default:
		return false
	}
	return true
}

// eventVariations4 adds the update events of some test variants to c. It
// returns false for a variant that it does not know.
func eventVariations4(c *eventVariation) bool {
	switch c.variation {
	case "failover-through-double-remote-gateway-triggered":
		chainID := c.makeChainID(&structs.DiscoveryTargetOpts{Datacenter: "dc2"})
		c.events = append(c.events, UpdateEvent{
			CorrelationID: "upstream-target:" + c.dbChainID + ":" + c.dbUID.String(),
			Result: &structs.IndexedCheckServiceNodes{
				Nodes: TestUpstreamNodesInStatus(c.t, "critical"),
			},
		},
			UpdateEvent{
				CorrelationID: "upstream-target:" + chainID + ":" + c.dbUID.String(),
				Result: &structs.IndexedCheckServiceNodes{
					Nodes: TestUpstreamNodesInStatusDC2(c.t, "critical"),
				},
			})
		fallthrough
	case "failover-through-double-remote-gateway":
		chainID := c.makeChainID(&structs.DiscoveryTargetOpts{Datacenter: "dc3"})
		c.events = append(c.events, UpdateEvent{
			CorrelationID: "upstream-target:" + chainID + ":" + c.dbUID.String(),
			Result: &structs.IndexedCheckServiceNodes{
				Nodes: TestUpstreamNodesDC2(c.t),
			},
		},
			UpdateEvent{
				CorrelationID: "mesh-gateway:dc2:" + c.dbUID.String(),
				Result: &structs.IndexedCheckServiceNodes{
					Nodes: TestGatewayNodesDC2(c.t),
				},
			},
			UpdateEvent{
				CorrelationID: "mesh-gateway:dc3:" + c.dbUID.String(),
				Result: &structs.IndexedCheckServiceNodes{
					Nodes: TestGatewayNodesDC3(c.t),
				},
			})
	default:
		return false
	}
	return true
}

// eventVariations5 adds the update events of some test variants to c. It
// returns false for a variant that it does not know.
func eventVariations5(c *eventVariation) bool {
	switch c.variation {
	case "failover-through-local-gateway-triggered":
		c.events = append(c.events, UpdateEvent{
			CorrelationID: "upstream-target:" + c.dbChainID + ":" + c.dbUID.String(),
			Result: &structs.IndexedCheckServiceNodes{
				Nodes: TestUpstreamNodesInStatus(c.t, "critical"),
			},
		})
		fallthrough
	case "failover-through-local-gateway":
		chainID := c.makeChainID(&structs.DiscoveryTargetOpts{Datacenter: "dc2"})
		c.events = append(c.events, UpdateEvent{
			CorrelationID: "upstream-target:" + chainID + ":" + c.dbUID.String(),
			Result: &structs.IndexedCheckServiceNodes{
				Nodes: TestUpstreamNodesDC2(c.t),
			},
		},
			UpdateEvent{
				CorrelationID: "mesh-gateway:dc1:" + c.dbUID.String(),
				Result: &structs.IndexedCheckServiceNodes{
					Nodes: TestGatewayNodesDC1(c.t),
				},
			})
	default:
		return false
	}
	return true
}

// eventVariations6 adds the update events of some test variants to c. It
// returns false for a variant that it does not know.
func eventVariations6(c *eventVariation) bool {
	switch c.variation {
	case "failover-through-double-local-gateway-triggered":
		db2ChainID := c.makeChainID(&structs.DiscoveryTargetOpts{Datacenter: "dc2"})
		c.events = append(c.events, UpdateEvent{
			CorrelationID: "upstream-target:" + c.dbChainID + ":" + c.dbUID.String(),
			Result: &structs.IndexedCheckServiceNodes{
				Nodes: TestUpstreamNodesInStatus(c.t, "critical"),
			},
		},
			UpdateEvent{
				CorrelationID: "upstream-target:" + db2ChainID + ":" + c.dbUID.String(),
				Result: &structs.IndexedCheckServiceNodes{
					Nodes: TestUpstreamNodesInStatusDC2(c.t, "critical"),
				},
			})
		fallthrough
	case "failover-through-double-local-gateway":
		db3ChainID := c.makeChainID(&structs.DiscoveryTargetOpts{Datacenter: "dc3"})
		c.events = append(c.events,
			UpdateEvent{
				CorrelationID: "upstream-target:" + db3ChainID + ":" + c.dbUID.String(),
				Result: &structs.IndexedCheckServiceNodes{
					Nodes: TestUpstreamNodesDC2(c.t),
				},
			},
			UpdateEvent{
				CorrelationID: "mesh-gateway:dc1:" + c.dbUID.String(),
				Result: &structs.IndexedCheckServiceNodes{
					Nodes: TestGatewayNodesDC1(c.t),
				},
			},
		)
	default:
		return false
	}
	return true
}

// eventVariations7 adds the update events of some test variants to c. It
// returns false for a variant that it does not know.
func eventVariations7(c *eventVariation) bool {
	switch c.variation {
	case "splitter-with-resolver-redirect-multidc":
		v1ChainID := c.makeChainID(&structs.DiscoveryTargetOpts{ServiceSubset: "v1"})
		v2ChainID := c.makeChainID(&structs.DiscoveryTargetOpts{ServiceSubset: "v2", Datacenter: "dc2"})
		c.events = append(c.events,
			UpdateEvent{
				CorrelationID: "upstream-target:" + v1ChainID + ":" + c.dbUID.String(),
				Result: &structs.IndexedCheckServiceNodes{
					Nodes: TestUpstreamNodes(c.t, "db"),
				},
			},
			UpdateEvent{
				CorrelationID: "upstream-target:" + v2ChainID + ":" + c.dbUID.String(),
				Result: &structs.IndexedCheckServiceNodes{
					Nodes: TestUpstreamNodesDC2(c.t),
				},
			},
		)
	case "chain-and-splitter":
	case "grpc-router":
	case "chain-and-router":
	case "lb-resolver":
	case "register-to-terminating-gateway":
	default:
		return false
	}
	return true
}

// chainVariations1 adds the config entries of some test variants to c. It
// returns false for a variant that it does not know.
func chainVariations1(c *chainVariation) bool {
	switch c.variation {
	case "default":
		// no config c.entries
	case "register-to-terminating-gateway":
	case "simple-with-overrides":
		c.compileSetup = func(req *discoverychain.CompileRequest) {
			req.OverrideMeshGateway.Mode = structs.MeshGatewayModeLocal
			req.OverrideProtocol = "grpc"
			req.OverrideConnectTimeout = 66 * time.Second
		}
		fallthrough
	case "simple":
		c.entries = append(c.entries,
			&structs.ServiceResolverConfigEntry{
				Kind:           structs.ServiceResolver,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				ConnectTimeout: 33 * time.Second,
				RequestTimeout: 33 * time.Second,
			},
		)
	case "external-sni":
		c.entries = append(c.entries,
			&structs.ServiceConfigEntry{
				Kind:           structs.ServiceDefaults,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				ExternalSNI:    "db.some.other.service.mesh",
			},
			&structs.ServiceResolverConfigEntry{
				Kind:           structs.ServiceResolver,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				ConnectTimeout: 33 * time.Second,
				RequestTimeout: 33 * time.Second,
			},
		)
	default:
		return false
	}
	return true
}

// chainVariations2 adds the config entries of some test variants to c. It
// returns false for a variant that it does not know.
func chainVariations2(c *chainVariation) bool {
	switch c.variation {
	case "failover":
		c.entries = append(c.entries,
			&structs.ServiceResolverConfigEntry{
				Kind:           structs.ServiceResolver,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				ConnectTimeout: 33 * time.Second,
				RequestTimeout: 33 * time.Second,
				Failover: map[string]structs.ServiceResolverFailover{
					"*": {
						Service: "fail",
					},
				},
			},
		)
	case "failover-through-remote-gateway-triggered", "failover-through-remote-gateway":
		c.entries = append(c.entries,
			&structs.ServiceConfigEntry{
				Kind:           structs.ServiceDefaults,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				MeshGateway: structs.MeshGatewayConfig{
					Mode: structs.MeshGatewayModeRemote,
				},
			},
			&structs.ServiceResolverConfigEntry{
				Kind:           structs.ServiceResolver,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				ConnectTimeout: 33 * time.Second,
				RequestTimeout: 33 * time.Second,
				Failover: map[string]structs.ServiceResolverFailover{
					"*": {
						Datacenters: []string{"dc2"},
					},
				},
			},
		)
	default:
		return false
	}
	return true
}

// chainVariations3 adds the config entries of some test variants to c. It
// returns false for a variant that it does not know.
func chainVariations3(c *chainVariation) bool {
	switch c.variation {
	case "failover-to-cluster-peer":
		target := structs.ServiceResolverFailoverTarget{
			Peer: "cluster-01",
		}

		if c.enterprise {
			target.Namespace = "ns9"
		}

		c.entries = append(c.entries,
			&structs.ServiceResolverConfigEntry{
				Kind:           structs.ServiceResolver,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				ConnectTimeout: 33 * time.Second,
				RequestTimeout: 33 * time.Second,
				Failover: map[string]structs.ServiceResolverFailover{
					"*": {
						Targets: []structs.ServiceResolverFailoverTarget{target},
					},
				},
			},
		)
	case "redirect-to-cluster-peer":
		redirect := &structs.ServiceResolverRedirect{
			Peer: "cluster-01",
		}
		if c.enterprise {
			redirect.Namespace = "ns9"
		}

		c.entries = append(c.entries,
			&structs.ServiceResolverConfigEntry{
				Kind:           structs.ServiceResolver,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				ConnectTimeout: 33 * time.Second,
				RequestTimeout: 33 * time.Second,
				Redirect:       redirect,
			},
		)
	default:
		return false
	}
	return true
}

// chainVariations4 adds the config entries of some test variants to c. It
// returns false for a variant that it does not know.
func chainVariations4(c *chainVariation) bool {
	switch c.variation {
	case "failover-through-double-remote-gateway-triggered", "failover-through-double-remote-gateway":
		c.entries = append(c.entries,
			&structs.ServiceConfigEntry{
				Kind:           structs.ServiceDefaults,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				MeshGateway: structs.MeshGatewayConfig{
					Mode: structs.MeshGatewayModeRemote,
				},
			},
			&structs.ServiceResolverConfigEntry{
				Kind:           structs.ServiceResolver,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				ConnectTimeout: 33 * time.Second,
				RequestTimeout: 33 * time.Second,
				Failover: map[string]structs.ServiceResolverFailover{
					"*": {
						Datacenters: []string{"dc2", "dc3"},
					},
				},
			},
		)
	default:
		return false
	}
	return true
}

// chainVariations5 adds the config entries of some test variants to c. It
// returns false for a variant that it does not know.
func chainVariations5(c *chainVariation) bool {
	switch c.variation {
	case "failover-through-local-gateway-triggered", "failover-through-local-gateway":
		c.entries = append(c.entries,
			&structs.ServiceConfigEntry{
				Kind:           structs.ServiceDefaults,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				MeshGateway: structs.MeshGatewayConfig{
					Mode: structs.MeshGatewayModeLocal,
				},
			},
			&structs.ServiceResolverConfigEntry{
				Kind:           structs.ServiceResolver,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				ConnectTimeout: 33 * time.Second,
				RequestTimeout: 33 * time.Second,
				Failover: map[string]structs.ServiceResolverFailover{
					"*": {
						Datacenters: []string{"dc2"},
					},
				},
			},
		)
	default:
		return false
	}
	return true
}

// chainVariations6 adds the config entries of some test variants to c. It
// returns false for a variant that it does not know.
func chainVariations6(c *chainVariation) bool {
	switch c.variation {
	case "failover-through-double-local-gateway-triggered", "failover-through-double-local-gateway":
		c.entries = append(c.entries,
			&structs.ServiceConfigEntry{
				Kind:           structs.ServiceDefaults,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				MeshGateway: structs.MeshGatewayConfig{
					Mode: structs.MeshGatewayModeLocal,
				},
			},
			&structs.ServiceResolverConfigEntry{
				Kind:           structs.ServiceResolver,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				ConnectTimeout: 33 * time.Second,
				RequestTimeout: 33 * time.Second,
				Failover: map[string]structs.ServiceResolverFailover{
					"*": {
						Datacenters: []string{"dc2", "dc3"},
					},
				},
			},
		)
	case "splitter-with-resolver-redirect-multidc":
		chainVariationSplitterWithResolverRedirectMultidc(c)
	case "chain-and-splitter":
		chainVariationChainAndSplitter(c)
	default:
		return false
	}
	return true
}

// chainVariations7 adds the config entries of some test variants to c. It
// returns false for a variant that it does not know.
func chainVariations7(c *chainVariation) bool {
	switch c.variation {
	case "grpc-router":
		c.entries = append(c.entries,
			&structs.ServiceResolverConfigEntry{
				Kind:           structs.ServiceResolver,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				ConnectTimeout: 33 * time.Second,
				RequestTimeout: 33 * time.Second,
			},
			&structs.ProxyConfigEntry{
				Kind:           structs.ProxyDefaults,
				Name:           structs.ProxyConfigGlobal,
				EnterpriseMeta: c.entMeta,
				Config: map[string]interface{}{
					"protocol": "grpc",
				},
			},
			&structs.ServiceRouterConfigEntry{
				Kind:           structs.ServiceRouter,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				Routes: []structs.ServiceRoute{
					{
						Match: &structs.ServiceRouteMatch{
							HTTP: &structs.ServiceRouteHTTPMatch{
								PathExact: "/fgrpc.PingServer/Ping",
							},
						},
						Destination: &structs.ServiceRouteDestination{
							Service: "prefix",
						},
					},
				},
			},
		)
	default:
		return false
	}
	return true
}

// chainVariations8 adds the config entries of some test variants to c. It
// returns false for a variant that it does not know.
func chainVariations8(c *chainVariation) bool {
	switch c.variation {
	case "chain-and-router":
		c.entries = append(c.entries,
			&structs.ServiceResolverConfigEntry{
				Kind:           structs.ServiceResolver,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				ConnectTimeout: 33 * time.Second,
				RequestTimeout: 33 * time.Second,
			},
			&structs.ProxyConfigEntry{
				Kind:           structs.ProxyDefaults,
				Name:           structs.ProxyConfigGlobal,
				EnterpriseMeta: c.entMeta,
				Config: map[string]interface{}{
					"protocol": "http",
				},
			},
			&structs.ServiceSplitterConfigEntry{
				Kind:           structs.ServiceSplitter,
				Name:           "split-3-ways",
				EnterpriseMeta: c.entMeta,
				Splits: []structs.ServiceSplit{
					{Weight: 95.5, Service: "big-side"},
					{Weight: 4, Service: "goldilocks-side"},
					{Weight: 0.5, Service: "lil-bit-side"},
				},
			},
			&structs.ServiceRouterConfigEntry{
				Kind:           structs.ServiceRouter,
				Name:           "db",
				EnterpriseMeta: c.entMeta,
				Routes:         slices.Concat(chainRouterRoutes1(), chainRouterRoutes2(), chainRouterRoutes3(), chainRouterRoutes4(), chainRouterRoutes5()),
			},
		)
	case "lb-resolver":
		chainVariationLbResolver(c)
	default:
		return false
	}
	return true
}

// chainVariationSplitterWithResolverRedirectMultidc adds the config entries of the "splitter-with-resolver-redirect-multidc" test variant
// to c.
func chainVariationSplitterWithResolverRedirectMultidc(c *chainVariation) {
	em := acl.NewEnterpriseMetaWithPartition(c.entMeta.PartitionOrDefault(), acl.NamespaceOrDefault(""))
	c.entries = append(c.entries,
		&structs.ProxyConfigEntry{
			Kind:           structs.ProxyDefaults,
			Name:           structs.ProxyConfigGlobal,
			EnterpriseMeta: em,
			Config: map[string]interface{}{
				"protocol": "http",
			},
		},
		&structs.ServiceSplitterConfigEntry{
			Kind:           structs.ServiceResolver,
			Name:           "db",
			EnterpriseMeta: c.entMeta,
			Splits: []structs.ServiceSplit{
				{Weight: 50, Service: "db-dc1"},
				{Weight: 50, Service: "db-dc2"},
			},
		},
		&structs.ServiceResolverConfigEntry{
			Kind:           structs.ServiceResolver,
			Name:           "db-dc1",
			EnterpriseMeta: c.entMeta,
			Redirect: &structs.ServiceResolverRedirect{
				Service:       "db",
				ServiceSubset: "v1",
				Datacenter:    "dc1",
			},
		},
		&structs.ServiceResolverConfigEntry{
			Kind:           structs.ServiceResolver,
			Name:           "db-dc2",
			EnterpriseMeta: c.entMeta,
			Redirect: &structs.ServiceResolverRedirect{
				Service:       "db",
				ServiceSubset: "v2",
				Datacenter:    "dc2",
			},
		},
		&structs.ServiceResolverConfigEntry{
			Kind:           structs.ServiceResolver,
			Name:           "db",
			EnterpriseMeta: c.entMeta,
			Subsets: map[string]structs.ServiceResolverSubset{
				"v1": {
					Filter: "Service.Meta.version == v1",
				},
				"v2": {
					Filter: "Service.Meta.version == v2",
				},
			},
		},
	)
}

// chainVariationChainAndSplitter adds the config entries of the "chain-and-splitter" test variant
// to c.
func chainVariationChainAndSplitter(c *chainVariation) {
	c.entries = append(c.entries,
		&structs.ServiceResolverConfigEntry{
			Kind:           structs.ServiceResolver,
			Name:           "db",
			EnterpriseMeta: c.entMeta,
			ConnectTimeout: 33 * time.Second,
			RequestTimeout: 33 * time.Second,
		},
		&structs.ProxyConfigEntry{
			Kind:           structs.ProxyDefaults,
			Name:           structs.ProxyConfigGlobal,
			EnterpriseMeta: c.entMeta,
			Config: map[string]interface{}{
				"protocol": "http",
			},
		},
		&structs.ServiceSplitterConfigEntry{
			Kind:           structs.ServiceSplitter,
			Name:           "db",
			EnterpriseMeta: c.entMeta,
			Splits: []structs.ServiceSplit{
				{
					Weight:  95.5,
					Service: "big-side",
					RequestHeaders: &structs.HTTPHeaderModifiers{
						Set: map[string]string{"x-split-leg": "big"},
					},
					ResponseHeaders: &structs.HTTPHeaderModifiers{
						Set: map[string]string{"x-split-leg": "big"},
					},
				},
				{
					Weight:  4,
					Service: "goldilocks-side",
					RequestHeaders: &structs.HTTPHeaderModifiers{
						Set: map[string]string{"x-split-leg": "goldilocks"},
					},
					ResponseHeaders: &structs.HTTPHeaderModifiers{
						Set: map[string]string{"x-split-leg": "goldilocks"},
					},
				},
				{
					Weight:  0.5,
					Service: "lil-bit-side",
					RequestHeaders: &structs.HTTPHeaderModifiers{
						Set: map[string]string{"x-split-leg": "small"},
					},
					ResponseHeaders: &structs.HTTPHeaderModifiers{
						Set: map[string]string{"x-split-leg": "small"},
					},
				},
			},
		},
	)
}

// chainVariationLbResolver adds the config entries of the "lb-resolver" test variant
// to c.
func chainVariationLbResolver(c *chainVariation) {
	c.entries = append(c.entries,
		&structs.ProxyConfigEntry{
			Kind:           structs.ProxyDefaults,
			Name:           structs.ProxyConfigGlobal,
			EnterpriseMeta: c.entMeta,
			Config: map[string]interface{}{
				"protocol": "http",
			},
		},
		&structs.ServiceSplitterConfigEntry{
			Kind:           structs.ServiceSplitter,
			Name:           "db",
			EnterpriseMeta: c.entMeta,
			Splits: []structs.ServiceSplit{
				{Weight: 95.5, Service: "something-else"},
				{Weight: 4.5, Service: "db"},
			},
		},
		&structs.ServiceResolverConfigEntry{
			Kind:           structs.ServiceResolver,
			Name:           "db",
			EnterpriseMeta: c.entMeta,
			LoadBalancer: &structs.LoadBalancer{
				Policy: "ring_hash",
				RingHashConfig: &structs.RingHashConfig{
					MinimumRingSize: 20,
					MaximumRingSize: 30,
				},
				HashPolicies: []structs.HashPolicy{
					{
						Field:      "cookie",
						FieldValue: "chocolate-chip",
						Terminal:   true,
					},
					{
						Field:        "cookie",
						FieldValue:   "chocolate-chip",
						CookieConfig: &structs.CookieConfig{Session: true},
					},
					{
						Field:      "header",
						FieldValue: "x-user-id",
					},
					{
						SourceIP: true,
						Terminal: true,
					},
				},
			},
		},
	)
}

// chainRouterRoutes1 returns part 1 of the routes of the "chain-and-router"
// test variant.
func chainRouterRoutes1() []structs.ServiceRoute {
	return []structs.ServiceRoute{
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathPrefix: "/prefix",
			}),
			Destination: toService("prefix"),
		},
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathExact: "/exact",
			}),
			Destination: toService("exact"),
		},
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathRegex: "/regex",
			}),
			Destination: toService("regex"),
		},
		{
			Match: httpMatchHeader(structs.ServiceRouteHTTPMatchHeader{
				Name:    "x-debug",
				Present: true,
			}),
			Destination: toService("hdr-present"),
		},
		{
			Match: httpMatchHeader(structs.ServiceRouteHTTPMatchHeader{
				Name:    "x-debug",
				Present: true,
				Invert:  true,
			}),
			Destination: toService("hdr-not-present"),
		},
		{
			Match: httpMatchHeader(structs.ServiceRouteHTTPMatchHeader{
				Name:  "x-debug",
				Exact: "exact",
			}),
			Destination: toService("hdr-exact"),
		},
		{
			Match: httpMatchHeader(structs.ServiceRouteHTTPMatchHeader{
				Name:   "x-debug",
				Prefix: "prefix",
			}),
			Destination: toService("hdr-prefix"),
		},
	}
}

// chainRouterRoutes2 returns part 2 of the routes of the "chain-and-router"
// test variant.
func chainRouterRoutes2() []structs.ServiceRoute {
	return []structs.ServiceRoute{
		{
			Match: httpMatchHeader(structs.ServiceRouteHTTPMatchHeader{
				Name:   "x-debug",
				Suffix: "suffix",
			}),
			Destination: toService("hdr-suffix"),
		},
		{
			Match: httpMatchHeader(structs.ServiceRouteHTTPMatchHeader{
				Name:  "x-debug",
				Regex: "regex",
			}),
			Destination: toService("hdr-regex"),
		},
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				Methods: []string{"GET", "PUT"},
			}),
			Destination: toService("just-methods"),
		},
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				Header: []structs.ServiceRouteHTTPMatchHeader{
					{
						Name:  "x-debug",
						Exact: "exact",
					},
				},
				Methods: []string{"GET", "PUT"},
			}),
			Destination: toService("hdr-exact-with-method"),
		},
		{
			Match: httpMatchParam(structs.ServiceRouteHTTPMatchQueryParam{
				Name:  "secretparam1",
				Exact: "exact",
			}),
			Destination: toService("prm-exact"),
		},
		{
			Match: httpMatchParam(structs.ServiceRouteHTTPMatchQueryParam{
				Name:  "secretparam2",
				Regex: "regex",
			}),
			Destination: toService("prm-regex"),
		},
	}
}

// chainRouterRoutes3 returns part 3 of the routes of the "chain-and-router"
// test variant.
func chainRouterRoutes3() []structs.ServiceRoute {
	return []structs.ServiceRoute{
		{
			Match: httpMatchParam(structs.ServiceRouteHTTPMatchQueryParam{
				Name:    "secretparam3",
				Present: true,
			}),
			Destination: toService("prm-present"),
		},
		{
			Match:       nil,
			Destination: toService("nil-match"),
		},
		{
			Match:       &structs.ServiceRouteMatch{},
			Destination: toService("empty-match-1"),
		},
		{
			Match: &structs.ServiceRouteMatch{
				HTTP: &structs.ServiceRouteHTTPMatch{},
			},
			Destination: toService("empty-match-2"),
		},
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathPrefix: "/prefix",
			}),
			Destination: &structs.ServiceRouteDestination{
				Service:       "prefix-rewrite-1",
				PrefixRewrite: "/",
			},
		},
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathPrefix: "/prefix",
			}),
			Destination: &structs.ServiceRouteDestination{
				Service:       "prefix-rewrite-2",
				PrefixRewrite: "/nested/newlocation",
			},
		},
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathPrefix: "/timeout",
			}),
			Destination: &structs.ServiceRouteDestination{
				Service:        "req-timeout",
				RequestTimeout: 33 * time.Second,
			},
		},
	}
}

// chainRouterRoutes4 returns part 4 of the routes of the "chain-and-router"
// test variant.
func chainRouterRoutes4() []structs.ServiceRoute {
	return []structs.ServiceRoute{
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathPrefix: "/idle-timeout",
			}),
			Destination: &structs.ServiceRouteDestination{
				Service:     "idle-timeout",
				IdleTimeout: 33 * time.Second,
			},
		},
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathPrefix: "/retry-connect",
			}),
			Destination: &structs.ServiceRouteDestination{
				Service:               "retry-connect",
				NumRetries:            15,
				RetryOnConnectFailure: true,
			},
		},
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathPrefix: "/retry-reset",
			}),
			Destination: &structs.ServiceRouteDestination{
				Service:    "retry-reset",
				NumRetries: 15,
				RetryOn:    []string{"reset"},
			},
		},
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathPrefix: "/retry-codes",
			}),
			Destination: &structs.ServiceRouteDestination{
				Service:            "retry-codes",
				NumRetries:         15,
				RetryOnStatusCodes: []uint32{401, 409, 451},
			},
		},
	}
}

// chainRouterRoutes5 returns part 5 of the routes of the "chain-and-router"
// test variant.
func chainRouterRoutes5() []structs.ServiceRoute {
	return []structs.ServiceRoute{
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathPrefix: "/retry-all",
			}),
			Destination: &structs.ServiceRouteDestination{
				Service:               "retry-all",
				RetryOnConnectFailure: true,
				RetryOn:               []string{"5xx", "gateway-error", "reset", "connect-failure", "envoy-ratelimited", "retriable-4xx", "refused-stream", "cancelled", "deadline-exceeded", "internal", "resource-exhausted", "unavailable"},
				RetryOnStatusCodes:    []uint32{401, 409, 451},
			},
		},
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathPrefix: "/split-3-ways",
			}),
			Destination: toService("split-3-ways"),
		},
		{
			Match: httpMatch(&structs.ServiceRouteHTTPMatch{
				PathExact: "/header-manip",
			}),
			Destination: &structs.ServiceRouteDestination{
				Service: "header-manip",
				RequestHeaders: &structs.HTTPHeaderModifiers{
					Add: map[string]string{
						"request": "bar",
					},
					Set: map[string]string{
						"bar": "baz",
					},
					Remove: []string{"qux"},
				},
				ResponseHeaders: &structs.HTTPHeaderModifiers{
					Add: map[string]string{
						"response": "bar",
					},
					Set: map[string]string{
						"bar": "baz",
					},
					Remove: []string{"qux"},
				},
			},
		},
	}
}

func httpMatch(http *structs.ServiceRouteHTTPMatch) *structs.ServiceRouteMatch {
	return &structs.ServiceRouteMatch{HTTP: http}
}

func httpMatchHeader(headers ...structs.ServiceRouteHTTPMatchHeader) *structs.ServiceRouteMatch {
	return httpMatch(&structs.ServiceRouteHTTPMatch{
		Header: headers,
	})
}

func httpMatchParam(params ...structs.ServiceRouteHTTPMatchQueryParam) *structs.ServiceRouteMatch {
	return httpMatch(&structs.ServiceRouteHTTPMatch{
		QueryParam: params,
	})
}

func toService(svc string) *structs.ServiceRouteDestination {
	return &structs.ServiceRouteDestination{Service: svc}
}
