// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"context"
	"sync"
	"time"

	lru "github.com/hashicorp/golang-lru"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// clientNamespaceCacheSize is the maximum number of namespaces that a
// client keeps for the namespace defaults (ADR-0024).
const clientNamespaceCacheSize = 128

// clientNamespaceEntry is a namespace in the cache of a client. ns is nil
// when the namespace does not exist.
type clientNamespaceEntry struct {
	ns      *structs.Namespace
	fetched time.Time
}

// clientPartitionEntry is a partition in the cache of a client. p is nil
// when the partition does not exist. It shares the cache of the namespaces,
// with the key prefix "partition:" (ADR-0025).
type clientPartitionEntry struct {
	p       *structs.Partition
	fetched time.Time
}

var clientACLCacheConfig = &structs.ACLCachesConfig{
	// The ACL cache configuration on client agents is more conservative than
	// on the servers. It is assumed that individual client agents will have
	// fewer distinct identities accessing the client than a server would
	// and thus can put smaller limits on the amount of ACL caching done.
	//
	// Identities - number of identities/acl tokens that can be cached
	Identities: 1024,
	// Policies - number of unparsed ACL policies that can be cached
	Policies: 128,
	// ParsedPolicies - number of parsed ACL policies that can be cached
	ParsedPolicies: 128,
	// Authorizers - number of compiled multi-policy effective policies that can be cached
	Authorizers: 256,
	// Roles - number of ACL roles that can be cached
	Roles: 128,
}

type clientACLResolverBackend struct {
	// TODO: un-embed
	*Client

	// nsOnce makes namespaces on the first use.
	nsOnce sync.Once
	// namespaces holds the namespaces of the namespace defaults, by name.
	namespaces *lru.Cache
}

func (c *clientACLResolverBackend) IsServerManagementToken(_ string) bool {
	return false
}

func (c *clientACLResolverBackend) ACLDatacenter() string {
	// For resolution running on clients servers within the current datacenter
	// must be queried first to pick up local tokens.
	return c.config.Datacenter
}

func (c *clientACLResolverBackend) ResolveIdentityFromToken(token string) (bool, structs.ACLIdentity, error) {
	// clients do no local identity resolution at the moment
	return false, nil, nil
}

func (c *clientACLResolverBackend) ResolvePolicyFromID(policyID string) (bool, *structs.ACLPolicy, error) {
	// clients do no local policy resolution at the moment
	return false, nil, nil
}

// ResolveNamespace gives the namespace with the name. A client reads it
// from the servers with the token of the identity, and keeps it for the
// role TTL. A token can always read its own namespace (ADR-0024). The cache
// key has the partition, because each partition has its own namespaces.
func (c *clientACLResolverBackend) ResolveNamespace(partition, name, token string) (*structs.Namespace, error) {
	c.nsOnce.Do(c.makeNamespaceCache)
	ttl := c.config.ACLResolverSettings.ACLRoleTTL
	key := acl.PartitionOrDefault(partition) + "/" + name
	if c.namespaces != nil {
		if raw, ok := c.namespaces.Get(key); ok {
			if entry, ok := raw.(clientNamespaceEntry); ok && time.Since(entry.fetched) < ttl {
				return entry.ns, nil
			}
		}
	}
	req := structs.NamespaceSpecificRequest{
		Datacenter:   c.config.Datacenter,
		Name:         name,
		Partition:    acl.NormalizePartition(partition),
		QueryOptions: structs.QueryOptions{Token: token, AllowStale: true},
	}
	var resp structs.NamespaceResponse
	if err := c.RPC(context.Background(), "Namespace.Read", &req, &resp); err != nil {
		return nil, err
	}
	if c.namespaces != nil {
		c.namespaces.Add(key, clientNamespaceEntry{ns: resp.Namespace, fetched: time.Now()})
	}
	return resp.Namespace, nil
}

// ResolvePartition gives the partition with the name. A client reads it
// from the servers with the token of the identity, and keeps it for the
// role TTL. A token can always read its own partition (ADR-0025).
func (c *clientACLResolverBackend) ResolvePartition(name, token string) (*structs.Partition, error) {
	c.nsOnce.Do(c.makeNamespaceCache)
	ttl := c.config.ACLResolverSettings.ACLRoleTTL
	key := "partition:" + acl.PartitionOrDefault(name)
	if c.namespaces != nil {
		if raw, ok := c.namespaces.Get(key); ok {
			if entry, ok := raw.(clientPartitionEntry); ok && time.Since(entry.fetched) < ttl {
				return entry.p, nil
			}
		}
	}
	req := structs.PartitionReadRequest{
		Datacenter:   c.config.Datacenter,
		Name:         acl.NormalizePartition(name),
		QueryOptions: structs.QueryOptions{Token: token, AllowStale: true},
	}
	var resp structs.PartitionResponse
	if err := c.RPC(context.Background(), "Partition.Read", &req, &resp); err != nil {
		return nil, err
	}
	if c.namespaces != nil {
		c.namespaces.Add(key, clientPartitionEntry{p: resp.Partition, fetched: time.Now()})
	}
	return resp.Partition, nil
}

// makeNamespaceCache makes the namespace cache. Without a cache, each
// resolve reads the namespace from the servers.
func (c *clientACLResolverBackend) makeNamespaceCache() {
	cache, err := lru.New(clientNamespaceCacheSize)
	if err != nil {
		c.logger.Warn("cannot make the namespace cache", "error", err)
		return
	}
	c.namespaces = cache
}

func (c *clientACLResolverBackend) ResolveRoleFromID(roleID string) (bool, *structs.ACLRole, error) {
	// clients do no local role resolution at the moment
	return false, nil, nil
}
