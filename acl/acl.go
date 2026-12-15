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

// SidecarProxySuffix is the end of the name of the sidecar proxy of a
// service. An export of a service also exports its sidecar proxy.
const SidecarProxySuffix = "-sidecar-proxy"

// ExportFetcher reads the exported services of the partitions (ADR-0025).
// Each function reads the current exports, so an authorizer in a cache uses
// each change of the exports.
type ExportFetcher interface {
	// ServiceExported reports whether the partition exports the service in
	// the namespace ns to the partition consumer.
	ServiceExported(partition, ns, service, consumer string) bool
	// NodeExported reports whether the node in the partition has an instance
	// of a service that the partition exports to the partition consumer.
	NodeExported(partition, node, consumer string) bool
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
