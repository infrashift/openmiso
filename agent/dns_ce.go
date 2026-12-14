// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/config"
)

// enterpriseDNSConfig holds the Enterprise DNS settings. CE has none.
type enterpriseDNSConfig struct{}

// getEnterpriseDNSConfig returns the Enterprise DNS settings of the agent.
func getEnterpriseDNSConfig(_ *config.RuntimeConfig) enterpriseDNSConfig {
	return enterpriseDNSConfig{}
}

// parseLocality gets the peer name or the datacenter from the labels of a DNS
// query. One label can hold a peer name or a datacenter, so the function
// returns it as "peerOrDatacenter". The caller or the RPC handler decides
// which one it is.
func (d *DNSServer) parseLocality(labels []string, _ *dnsConfig) (queryLocality, bool) {
	locality := queryLocality{
		EnterpriseMeta: d.defaultEnterpriseMeta,
	}

	switch len(labels) {
	case 2, 4:
		// The function accepts these formats:
		// - [.<datacenter>.dc]
		// - [.<peer>.peer]
		for i := 0; i < len(labels); i += 2 {
			switch labels[i+1] {
			case "dc":
				locality.datacenter = labels[i]
			case "peer":
				locality.peer = labels[i]
			default:
				return queryLocality{}, false
			}
		}
		// A query cannot have both a datacenter and a peer.
		if locality.datacenter != "" && locality.peer != "" {
			return queryLocality{}, false
		}
		return locality, true
	case 1:
		return queryLocality{peerOrDatacenter: labels[0]}, true

	case 0:
		return queryLocality{}, true
	}

	return queryLocality{}, false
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

// serviceCanonicalDNSName returns the canonical DNS name of a service.
func serviceCanonicalDNSName(name, datacenter, domain string, _ *acl.EnterpriseMeta) string {
	return fmt.Sprintf("%s.%s.%s.%s", name, queryKindService, datacenter, domain)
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
