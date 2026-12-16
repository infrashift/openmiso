// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	_ "embed"
	"fmt"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"

	"github.com/infrashift/openmiso/lib/assert"
)

// policySchema is the CUE text of the #Policy schema. go:embed needs a package
// variable, and no code changes it.
//
//go:embed policy.cue
var policySchema string // semscope: allow(NASA-P10-06) go:embed needs a package variable

// ruleBody holds the fields of one rule.
type ruleBody struct {
	Policy     string         `json:"policy"`
	Intentions string         `json:"intentions"`
	Admission  *admissionBody `json:"admission"`
}

// admissionBody holds the fields of the admission policy of a key rule.
type admissionBody struct {
	Constraint  string `json:"constraint"`
	Enforcement string `json:"enforcement"`
}

// keyRule gives the key rule of the name or prefix.
func (r *ruleBody) keyRule(label string) *KeyRule {
	rule := &KeyRule{Prefix: label, Policy: r.Policy}
	if r.Admission != nil {
		rule.Admissions = []*Admission{{Constraint: r.Admission.Constraint, Enforcement: r.Admission.Enforcement}}
	}
	return rule
}

// parseCUERules parses ACL rules in CUE or JSON. It checks the rules against
// the #Policy schema. The rules of each resource keep the order of the text.
func parseCUERules(rules string) (*Policy, error) {
	ctx := cuecontext.New()
	schema := ctx.CompileString(policySchema, cue.Filename("policy.cue")).LookupPath(cue.ParsePath("#Policy"))
	if err := schema.Err(); err != nil {
		return nil, fmt.Errorf("compile the ACL policy schema: %w", err)
	}
	v := ctx.CompileString(rules, cue.Filename("rules"))
	if err := v.Err(); err != nil {
		return nil, err
	}
	v = schema.Unify(v)
	if err := v.Validate(cue.Concrete(true)); err != nil {
		return nil, err
	}

	p := &Policy{}
	strs := []struct {
		name string
		dst  *string
	}{
		{"acl", &p.ACL},
		{"keyring", &p.Keyring},
		{"operator", &p.Operator},
		{"mesh", &p.Mesh},
		{"peering", &p.Peering},
	}
	for _, f := range strs {
		if err := decodeString(v, f.name, f.dst); err != nil {
			return nil, err
		}
	}
	if err := decodeRuleLists(v, p); err != nil {
		return nil, err
	}
	if err := decodeNamespaceBlocks(v, "namespace", &p.Namespaces); err != nil {
		return nil, err
	}
	if err := decodeNamespaceBlocks(v, "namespace_prefix", &p.NamespacePrefixes); err != nil {
		return nil, err
	}
	if err := decodePartitionBlocks(v, "partition", &p.Partitions); err != nil {
		return nil, err
	}
	if err := decodePartitionBlocks(v, "partition_prefix", &p.PartitionPrefixes); err != nil {
		return nil, err
	}
	return p, nil
}

// partitionStrings gives the string fields of a partition block and their
// destinations in rule.
func partitionStrings(rule *PartitionRule) []struct {
	field string
	dst   *string
} {
	return []struct {
		field string
		dst   *string
	}{{string(ResourceACL), &rule.ACL}, {string(ResourceMesh), &rule.Mesh}, {string(ResourcePeering), &rule.Peering}}
}

// decodePartitionBlocks adds the blocks of the CUE field name to dst. The
// blocks keep the order of the text (ADR-0025).
func decodePartitionBlocks(v cue.Value, name string, dst *[]*PartitionRule) error {
	f := v.LookupPath(cue.MakePath(cue.Str(name)))
	if !f.Exists() {
		return nil
	}
	it, err := f.Fields()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	for it.Next() {
		label := it.Selector().Unquoted()
		block := &Policy{}
		if err := decodeRuleLists(it.Value(), block); err != nil {
			return fmt.Errorf("%s %q: %w", name, label, err)
		}
		rule := &PartitionRule{Name: label, PolicyRules: block.PolicyRules}
		for _, s := range partitionStrings(rule) {
			if err := decodeString(it.Value(), s.field, s.dst); err != nil {
				return fmt.Errorf("%s %q: %w", name, label, err)
			}
		}
		if err := decodeNamespaceBlocks(it.Value(), "namespace", &rule.Namespaces); err != nil {
			return fmt.Errorf("%s %q: %w", name, label, err)
		}
		if err := decodeNamespaceBlocks(it.Value(), "namespace_prefix", &rule.NamespacePrefixes); err != nil {
			return fmt.Errorf("%s %q: %w", name, label, err)
		}
		*dst = append(*dst, rule)
	}
	return nil
}

// decodeNamespaceBlocks adds the blocks of the CUE field name to dst. The
// blocks keep the order of the text (ADR-0024).
func decodeNamespaceBlocks(v cue.Value, name string, dst *[]*NamespaceRule) error {
	f := v.LookupPath(cue.MakePath(cue.Str(name)))
	if !f.Exists() {
		return nil
	}
	it, err := f.Fields()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	for it.Next() {
		label := it.Selector().Unquoted()
		block := &Policy{}
		if err := decodeRuleLists(it.Value(), block); err != nil {
			return fmt.Errorf("%s %q: %w", name, label, err)
		}
		rule := &NamespaceRule{Name: label, PolicyRules: block.PolicyRules}
		if err := decodeString(it.Value(), "acl", &rule.ACL); err != nil {
			return fmt.Errorf("%s %q: %w", name, label, err)
		}
		if err := decodeString(it.Value(), "policy", &rule.Policy); err != nil {
			return fmt.Errorf("%s %q: %w", name, label, err)
		}
		*dst = append(*dst, rule)
	}
	return nil
}

// decodeString sets dst to the string field name, if the field exists.
func decodeString(v cue.Value, name string, dst *string) error {
	f := v.LookupPath(cue.MakePath(cue.Str(name)))
	if !f.Exists() {
		return nil
	}
	s, err := f.String()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	*dst = s
	return nil
}

// ruleLists are the CUE fields that hold one rule for each name or prefix.
func ruleLists() []string {
	return []string{
		"agent", "agent_prefix", "key", "key_prefix", "node", "node_prefix",
		"service", "service_prefix", "session", "session_prefix",
		"event", "event_prefix", "query", "query_prefix",
	}
}

// decodeRuleLists sets the rule lists of p. The rules of each list keep the
// order of the text.
func decodeRuleLists(v cue.Value, p *Policy) error {
	for _, name := range ruleLists() {
		f := v.LookupPath(cue.MakePath(cue.Str(name)))
		if !f.Exists() {
			continue
		}
		it, err := f.Fields()
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		for it.Next() {
			label := it.Selector().Unquoted()
			var r ruleBody
			if err := it.Value().Decode(&r); err != nil {
				return fmt.Errorf("%s %q: %w", name, label, err)
			}
			addRule(p, name, label, r)
		}
	}
	return nil
}

// addRule adds the rule of one name or prefix to the list of p.
func addRule(p *Policy, list, label string, r ruleBody) {
	switch list {
	case "agent":
		p.Agents = append(p.Agents, &AgentRule{Node: label, Policy: r.Policy})
	case "agent_prefix":
		p.AgentPrefixes = append(p.AgentPrefixes, &AgentRule{Node: label, Policy: r.Policy})
	case "key":
		p.Keys = append(p.Keys, r.keyRule(label))
	case "key_prefix":
		p.KeyPrefixes = append(p.KeyPrefixes, r.keyRule(label))
	case "node":
		p.Nodes = append(p.Nodes, &NodeRule{Name: label, Policy: r.Policy})
	case "node_prefix":
		p.NodePrefixes = append(p.NodePrefixes, &NodeRule{Name: label, Policy: r.Policy})
	case "service":
		p.Services = append(p.Services, &ServiceRule{Name: label, Policy: r.Policy, Intentions: r.Intentions})
	case "service_prefix":
		p.ServicePrefixes = append(p.ServicePrefixes, &ServiceRule{Name: label, Policy: r.Policy, Intentions: r.Intentions})
	case "session":
		p.Sessions = append(p.Sessions, &SessionRule{Node: label, Policy: r.Policy})
	case "session_prefix":
		p.SessionPrefixes = append(p.SessionPrefixes, &SessionRule{Node: label, Policy: r.Policy})
	case "event":
		p.Events = append(p.Events, &EventRule{Event: label, Policy: r.Policy})
	case "event_prefix":
		p.EventPrefixes = append(p.EventPrefixes, &EventRule{Event: label, Policy: r.Policy})
	case "query":
		p.PreparedQueries = append(p.PreparedQueries, &PreparedQueryRule{Prefix: label, Policy: r.Policy})
	case "query_prefix":
		p.PreparedQueryPrefixes = append(p.PreparedQueryPrefixes, &PreparedQueryRule{Prefix: label, Policy: r.Policy})
	default:
		assert.That(false, "addRule: unknown rule list "+list)
	}
}
