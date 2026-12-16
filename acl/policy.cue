// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// The schema of the ACL policy rules (ADR-0007). The schema checks the
// structure of the rules. acl.PolicyRules.Validate checks the access levels,
// so the error text of an incorrect level does not change.
package acl

// #Rule is the rule of one resource name or prefix.
#Rule: {
	policy?: string
}

// #KeyRule is a #Rule that can also have an admission policy (ADR-0030). The
// constraint is CUE text for the fields key, value and flags of a write.
#KeyRule: {
	policy?: string
	admission?: {
		constraint!:  string
		enforcement?: string
	}
}

// #ServiceRule is a #Rule that can also set the access to the intentions.
#ServiceRule: {
	policy?:     string
	intentions?: string
}

// #NamespacePolicy is the set of rules of one namespace block (ADR-0024).
// The policy field sets the access to the namespace itself.
#NamespacePolicy: {
	policy?:         string
	acl?:            string
	key?:            [string]: #KeyRule
	key_prefix?:     [string]: #KeyRule
	node?:           [string]: #Rule
	node_prefix?:    [string]: #Rule
	service?:        [string]: #ServiceRule
	service_prefix?: [string]: #ServiceRule
	session?:        [string]: #Rule
	session_prefix?: [string]: #Rule
}

// #PartitionPolicy is the set of rules of one partition block (ADR-0025).
// The top-level rules apply in the default namespace of the partition. The
// block has no rule for the whole cluster: no agent, event, query, keyring
// or operator rule.
#PartitionPolicy: {
	acl?:              string
	key?:              [string]: #KeyRule
	key_prefix?:       [string]: #KeyRule
	node?:             [string]: #Rule
	node_prefix?:      [string]: #Rule
	service?:          [string]: #ServiceRule
	service_prefix?:   [string]: #ServiceRule
	session?:          [string]: #Rule
	session_prefix?:   [string]: #Rule
	mesh?:             string
	peering?:          string
	namespace?:        [string]: #NamespacePolicy
	namespace_prefix?: [string]: #NamespacePolicy
}

// #Policy is the set of rules of one ACL policy. A definition is closed, so
// an unknown key is an error.
#Policy: {
	acl?:            string
	agent?:          [string]: #Rule
	agent_prefix?:   [string]: #Rule
	key?:            [string]: #KeyRule
	key_prefix?:     [string]: #KeyRule
	node?:           [string]: #Rule
	node_prefix?:    [string]: #Rule
	service?:        [string]: #ServiceRule
	service_prefix?: [string]: #ServiceRule
	session?:        [string]: #Rule
	session_prefix?: [string]: #Rule
	event?:          [string]: #Rule
	event_prefix?:   [string]: #Rule
	query?:          [string]: #Rule
	query_prefix?:   [string]: #Rule
	keyring?:        string
	operator?:       string
	mesh?:           string
	peering?:        string
	namespace?:        [string]: #NamespacePolicy
	namespace_prefix?: [string]: #NamespacePolicy
	partition?:        [string]: #PartitionPolicy
	partition_prefix?: [string]: #PartitionPolicy
}
