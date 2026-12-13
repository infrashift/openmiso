// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package acl holds the ACL policies, the rules of the policies and the
// authorizers that make the decisions for the rules.
package acl

// The names and IDs that the ACL system keeps for itself.
const (
	// WildcardName is the default name that matches all the resources.
	WildcardName = "*"

	// AnonymousTokenID is the AccessorID of the anonymous token. To show
	// it in a log or to a user, use AliasIfAnonymousToken.
	AnonymousTokenID = "00000000-0000-0000-0000-000000000002"
	// AnonymousTokenAlias is the name of the anonymous token in logs.
	AnonymousTokenAlias = "anonymous token"
	// AnonymousTokenSecret is the SecretID of the anonymous token.
	AnonymousTokenSecret = "anonymous"

	// ReservedBuiltinPrefix starts the names of the built-in policies.
	ReservedBuiltinPrefix = "builtin/"
)

// Config holds the settings for the parse and the enforcement of the
// policies.
type Config struct {
	// WildcardName is the name that matches all the resources.
	WildcardName string

	EnterpriseConfig
}

// ExportFetcher gives the services that a partition exports.
type ExportFetcher interface {
	// ExportsForPartition gives the exported services of a partition.
	ExportsForPartition(partition string) ExportedServices
}

// ExportedServices holds the services that a partition exports.
type ExportedServices struct {
	// Data maps a namespace to a service to the partitions that get the
	// service. It also has the names of the sidecar proxies. For example,
	// when "web" is in the map, "web-sidecar-proxy" is also in the map.
	Data map[string]map[string][]string
}

// GetWildcardName gives the wildcard name of the configuration. When c is
// nil or has no wildcard name, it gives WildcardName.
func (c *Config) GetWildcardName() string {
	if c == nil || c.WildcardName == "" {
		return WildcardName
	}
	return c.WildcardName
}

// Close releases the resources of the configuration.
func (c *Config) Close() {
	if c != nil {
		c.EnterpriseConfig.Close()
	}
}

// AliasIfAnonymousToken gives AnonymousTokenAlias when accessorID is
// AnonymousTokenID. Else it gives accessorID. Use it to write an accessor
// ID to a log.
func AliasIfAnonymousToken(accessorID string) string {
	if accessorID == AnonymousTokenID {
		return AnonymousTokenAlias
	}
	return accessorID
}
