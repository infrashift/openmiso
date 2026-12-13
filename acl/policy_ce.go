// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"fmt"
)

// EnterprisePolicyMeta holds the enterprise data of a policy, for example
// its namespace. TODO(ADR-0013): it has no fields yet.
type EnterprisePolicyMeta struct{}

// EnterpriseRule holds the enterprise part of a rule. TODO(ADR-0013): it
// has no fields yet.
type EnterpriseRule struct{}

// Check checks the enterprise part of a rule. It has no checks yet.
func (r *EnterpriseRule) Check(string, *Config) error {
	return nil
}

// EnterprisePolicyRules holds the enterprise rules of a policy.
// TODO(ADR-0013): it has no fields yet.
type EnterprisePolicyRules struct{}

// Check checks the enterprise rules. It has no checks yet.
func (r *EnterprisePolicyRules) Check(*Config) error {
	return nil
}

func decodeRules(rules string, _ *Config, _ *EnterprisePolicyMeta) (*Policy, error) {
	p, err := parseCUERules(rules)
	if err != nil {
		return nil, fmt.Errorf("failed to parse ACL rules: %w", err)
	}
	return p, nil
}
