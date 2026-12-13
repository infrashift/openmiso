// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// remoteGatewayHostnameEndpoints returns the mesh gateways of a chain target
// that have a DNS host name as their WAN address. It returns them only when
// the proxy reaches the target through a mesh gateway in remote mode.
//
// Envoy cannot resolve a host name that it gets from EDS, and it rejects the
// load assignment. When this function returns endpoints, the cluster must use
// DNS discovery with these endpoints, and EDS must skip the cluster. When the
// gateways have both host names and IP addresses, the cluster uses only the
// host names, as the other gateway clusters do.
func remoteGatewayHostnameEndpoints(
	target *structs.DiscoveryTarget,
	localKey proxycfg.GatewayKey,
	gatewayEndpoints map[string]structs.CheckServiceNodes,
) structs.CheckServiceNodes {
	if target == nil || target.Peer != "" || target.MeshGateway.Mode != structs.MeshGatewayModeRemote {
		return nil
	}
	if localKey.Matches(target.Datacenter, target.Partition) {
		return nil
	}
	key := proxycfg.GatewayKey{Datacenter: target.Datacenter, Partition: target.Partition}
	assert.That(!localKey.Matches(key.Datacenter, key.Partition), "the key is not the local gateway key")
	gateways := gatewayEndpoints[key.String()]
	var out structs.CheckServiceNodes
	for _, n := range gateways {
		// semscope: allow(NASA-P10-07) the Raft index and the port do not tell if the address is a host name
		_, addr, _ := n.BestAddress(true)
		if !structs.IsIP(addr) {
			out = append(out, n)
		}
	}
	assert.That(len(out) <= len(gateways), "the result is a subset of the gateways")
	return out
}
