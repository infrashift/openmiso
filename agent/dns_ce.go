// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/config"
	"github.com/infrashift/openmiso/agent/structs"
)

// enterpriseDNSConfig holds the Enterprise DNS settings. CE has none.
type enterpriseDNSConfig struct{}

// getEnterpriseDNSConfig returns the Enterprise DNS settings of the agent.
func getEnterpriseDNSConfig(_ *config.RuntimeConfig) enterpriseDNSConfig {
	return enterpriseDNSConfig{}
}

// Labels that name the part of a DNS query locality (ADR-0024).
const (
	localityKeyDatacenter = "dc"
	localityKeyPeer       = "peer"
	localityKeyNamespace  = "ns"
	localityKeyPartition  = "ap"

	// dnsDefaultPartition is the only partition name that a DNS query
	// accepts. acl.DefaultPartitionName is "" in OpenMiso.
	dnsDefaultPartition = "default"
)

// maxLocalityLabels is the largest number of locality labels: one value and
// one key for each of ns, ap, and dc or peer.
const maxLocalityLabels = 6

// parseLocality gets the namespace and the peer name or the datacenter from
// the labels of a DNS query (ADR-0024). It accepts these forms:
//   - no labels;
//   - <datacenter or peer>;
//   - <namespace>.<datacenter or peer>;
//   - pairs of <value>.<key>, with the keys ns, ap, dc and peer.
//
// A label without a key can hold a peer name or a datacenter, so the
// function returns it as "peerOrDatacenter". The caller or the RPC handler
// decides which one it is. A query without a namespace uses "default".
func (d *DNSServer) parseLocality(labels []string, _ *dnsConfig) (queryLocality, bool) {
	locality := queryLocality{EnterpriseMeta: d.defaultEnterpriseMeta}
	switch {
	case len(labels) == 0:
		return locality, true
	case len(labels) == 1:
		locality.peerOrDatacenter = labels[0]
		return locality, true
	case len(labels) == 2 && !isLocalityKey(labels[1]):
		if !setLocalityNamespace(&locality, labels[0]) {
			return queryLocality{}, false
		}
		locality.peerOrDatacenter = labels[1]
		return locality, true
	case len(labels)%2 == 0 && len(labels) <= maxLocalityLabels:
		return parseLocalityPairs(&locality, labels)
	default:
		return queryLocality{}, false
	}
}

// isLocalityKey reports whether label is a key of a locality pair.
func isLocalityKey(label string) bool {
	switch label {
	case localityKeyDatacenter, localityKeyPeer, localityKeyNamespace, localityKeyPartition:
		return true
	default:
		return false
	}
}

// parseLocalityPairs parses labels as pairs of <value>.<key>. Each key can
// occur one time. The partition must be "default", and a query cannot have
// both a datacenter and a peer. It changes locality and gives a copy of it.
func parseLocalityPairs(locality *queryLocality, labels []string) (queryLocality, bool) {
	seen := make(map[string]bool, len(labels)/2)
	for i := 0; i < len(labels); i += 2 {
		value, key := labels[i], labels[i+1]
		if seen[key] {
			return queryLocality{}, false
		}
		seen[key] = true
		ok := true
		switch key {
		case localityKeyDatacenter:
			locality.datacenter = value
		case localityKeyPeer:
			locality.peer = value
		case localityKeyNamespace:
			ok = setLocalityNamespace(locality, value)
		case localityKeyPartition:
			ok = value == dnsDefaultPartition
		default:
			ok = false
		}
		if !ok {
			return queryLocality{}, false
		}
	}
	if locality.datacenter != "" && locality.peer != "" {
		return queryLocality{}, false
	}
	return *locality, true
}

// setLocalityNamespace sets the namespace of the locality. It gives false
// when name is not a valid namespace name. The wildcard is not valid.
func setLocalityNamespace(locality *queryLocality, name string) bool {
	if acl.ValidateNamespaceName(name) != nil {
		return false
	}
	locality.EnterpriseMeta = structs.NewEnterpriseMetaInDefaultPartition(name)
	return true
}

// parseSamenessGroupLocality calls parseLocality in CE. It returns false
// when the labels are not valid.
func (d *DNSServer) parseSamenessGroupLocality(cfg *dnsConfig, labels []string) ([]queryLocality, bool) {
	locality, ok := d.parseLocality(labels, cfg)
	if !ok {
		return nil, false
	}
	return []queryLocality{locality}, true
}

// serviceCanonicalDNSName returns the canonical DNS name of a service. A
// service outside the default namespace gets the form
// <name>.service.<namespace>.ns.<datacenter>.dc.<domain> (ADR-0024).
func serviceCanonicalDNSName(name, datacenter, domain string, entMeta *acl.EnterpriseMeta) string {
	if entMeta == nil || entMeta.InDefaultNamespace() {
		return fmt.Sprintf("%s.%s.%s.%s", name, queryKindService, datacenter, domain)
	}
	return fmt.Sprintf("%s.%s.%s.%s.%s.%s.%s", name, queryKindService, entMeta.NamespaceOrDefault(),
		localityKeyNamespace, datacenter, localityKeyDatacenter, domain)
}

// nodeCanonicalDNSName returns the canonical DNS name of a node.
func nodeCanonicalDNSName(lookup *serviceLookup, nodeName, respDomain string) string {
	if lookup.PeerName != "" {
		// We must return a more-specific DNS name for peering so
		// that there is no ambiguity with lookups.
		return fmt.Sprintf("%s.node.%s.peer.%s",
			nodeName,
			lookup.PeerName,
			respDomain)
	}
	// Return a simpler format for non-peering nodes.
	return fmt.Sprintf("%s.node.%s.%s", nodeName, lookup.Datacenter, respDomain)
}
