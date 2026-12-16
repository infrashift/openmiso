// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"strings"

	"github.com/infrashift/openmiso/acl"
)

// The names of the built-in policy templates (ADR-0032).
const (
	ACLTemplateService     = "builtin/service"
	ACLTemplateNode        = "builtin/node"
	ACLTemplateDNS         = "builtin/dns"
	ACLTemplateNomadServer = "builtin/nomad-server"
)

const (
	// aclTemplateVar is the only variable of a template. Its value has only
	// letters, digits, "-" and "_", so the rules need no escape sequence.
	aclTemplateVar = "{{.Name}}"

	aclTemplateNameSchema = `{
	"type": "object",
	"properties": {
		"Name": {"type": "string", "minLength": 1}
	},
	"required": ["Name"]
}`

	aclTemplateServiceRules = `
service: "{{.Name}}": policy: "write"
service: "{{.Name}}-sidecar-proxy": policy: "write"
service_prefix: "": policy: "read"
node_prefix: "": policy: "read"`

	aclTemplateNodeRules = `
node: "{{.Name}}": policy: "write"
service_prefix: "": policy: "read"`

	aclTemplateDNSRules = `
node_prefix: "": policy: "read"
service_prefix: "": policy: "read"
query_prefix: "": policy: "read"`

	aclTemplateNomadServerRules = `
acl: "write"
agent_prefix: "": policy: "read"
node_prefix: "": policy: "read"
service_prefix: "": policy: "write"`
)

// ACLTemplate is a built-in policy template.
type ACLTemplate struct {
	TemplateName string
	// Schema is the JSON schema of the variables. It is empty for a template
	// without variables.
	Schema string
	// Template is the text of the rules.
	Template string
}

// ACLTemplates returns the built-in templates, in the sequence of their names.
func ACLTemplates() []ACLTemplate {
	return []ACLTemplate{
		{TemplateName: ACLTemplateDNS, Template: aclTemplateDNSRules},
		{TemplateName: ACLTemplateNode, Schema: aclTemplateNameSchema, Template: aclTemplateNodeRules},
		{TemplateName: ACLTemplateNomadServer, Template: aclTemplateNomadServerRules},
		{TemplateName: ACLTemplateService, Schema: aclTemplateNameSchema, Template: aclTemplateServiceRules},
	}
}

// ACLTemplateByName returns the built-in template with the name.
func ACLTemplateByName(name string) (ACLTemplate, bool) {
	for _, t := range ACLTemplates() {
		if t.TemplateName == name {
			return t, true
		}
	}
	return ACLTemplate{}, false
}

// rules puts the variables into the text of the template.
func (t *ACLTemplate) rules(vars *ACLTemplatedPolicyVariables) (string, error) {
	name := ""
	if vars != nil {
		name = vars.Name
	}
	if t.Schema == "" {
		if name != "" {
			return "", fmt.Errorf("templated policy %q has no variables", t.TemplateName)
		}
		return t.Template, nil
	}
	if name == "" {
		return "", fmt.Errorf("templated policy %q needs the variable Name", t.TemplateName)
	}
	valid := acl.IsValidServiceIdentityName(name)
	if t.TemplateName == ACLTemplateNode {
		valid = acl.IsValidNodeIdentityName(name)
	}
	if !valid {
		return "", fmt.Errorf("templated policy %q has an invalid Name. Only lowercase alphanumeric characters, '-' and '_' are allowed", t.TemplateName)
	}
	return strings.ReplaceAll(t.Template, aclTemplateVar, name), nil
}

// ACLTemplatedPolicyVariables has the values of the variables of a template.
type ACLTemplatedPolicyVariables struct {
	Name string `json:",omitempty"`
}

// Clone returns a copy of the variables.
func (v *ACLTemplatedPolicyVariables) Clone() *ACLTemplatedPolicyVariables {
	if v == nil {
		return nil
	}
	v2 := *v
	return &v2
}

// ACLTemplatedPolicy gives a token or a role the rules of a built-in template.
type ACLTemplatedPolicy struct {
	TemplateName      string
	TemplateVariables *ACLTemplatedPolicyVariables `json:",omitempty"`
}

// Clone returns a deep copy of the templated policy.
func (p *ACLTemplatedPolicy) Clone() *ACLTemplatedPolicy {
	return &ACLTemplatedPolicy{TemplateName: p.TemplateName, TemplateVariables: p.TemplateVariables.Clone()}
}

// variableName returns the value of the variable Name.
func (p *ACLTemplatedPolicy) variableName() string {
	if p.TemplateVariables == nil {
		return ""
	}
	return p.TemplateVariables.Name
}

// AddToHash adds the templated policy to the hash of a token or a role. The zero
// bytes keep two different lists from the same hash.
func (p *ACLTemplatedPolicy) AddToHash(h hash.Hash) {
	h.Write([]byte(p.TemplateName + "\x00" + p.variableName() + "\x00"))
}

// EstimateSize returns the approximate size of the templated policy in bytes.
func (p *ACLTemplatedPolicy) EstimateSize() int {
	return len(p.TemplateName) + len(p.variableName())
}

// SyntheticPolicy returns the policy that the template makes. It returns an error
// for an unknown template and for incorrect variables.
func (p *ACLTemplatedPolicy) SyntheticPolicy(entMeta *acl.EnterpriseMeta) (*ACLPolicy, error) {
	if p.TemplateName == "" {
		return nil, errors.New("templated policy has no TemplateName")
	}
	template, ok := ACLTemplateByName(p.TemplateName)
	if !ok {
		return nil, fmt.Errorf("unknown templated policy %q", p.TemplateName)
	}
	rules, err := template.rules(p.TemplateVariables)
	if err != nil {
		return nil, err
	}

	sum := sha256.Sum256([]byte(p.TemplateName + "\x00" + rules))
	hashID := hex.EncodeToString(sum[:])
	policy := &ACLPolicy{
		ID:          hashID,
		Name:        "synthetic-policy-" + hashID,
		Description: "synthetic policy generated from templated policy: " + p.TemplateName,
		Rules:       rules,
	}
	policy.Merge(entMeta)
	policy.SetHash(true)
	return policy, nil
}

// Check returns an error if a token in the tenancy of entMeta cannot use the
// templated policy. For example, a policy in a namespace other than default cannot
// have a node rule with write. Without this check, the servers refuse the token at
// each use.
func (p *ACLTemplatedPolicy) Check(entMeta *acl.EnterpriseMeta) error {
	policy, err := p.SyntheticPolicy(entMeta)
	if err != nil {
		return err
	}
	if _, err := acl.NewPolicyFromSource(policy.Rules, nil, policy.EnterprisePolicyMeta()); err != nil {
		return fmt.Errorf("templated policy %q: %w", p.TemplateName, err)
	}
	return nil
}

// ACLTemplatedPolicies is the list of the templated policies of a token or a role.
type ACLTemplatedPolicies []*ACLTemplatedPolicy

// Clone returns a deep copy of the list. It returns nil for an empty list.
func (ps ACLTemplatedPolicies) Clone() ACLTemplatedPolicies {
	if len(ps) == 0 {
		return nil
	}
	out := make(ACLTemplatedPolicies, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.Clone())
	}
	return out
}

// Deduplicate returns a copy of the list without duplicates.
func (ps ACLTemplatedPolicies) Deduplicate() ACLTemplatedPolicies {
	if len(ps) == 0 {
		return nil
	}
	type key struct{ template, name string }
	seen := make(map[key]struct{}, len(ps))
	out := make(ACLTemplatedPolicies, 0, len(ps))
	for _, p := range ps {
		k := key{p.TemplateName, p.variableName()}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, p.Clone())
	}
	return out
}

// Normalize checks each templated policy and removes the duplicates.
func (ps ACLTemplatedPolicies) Normalize(entMeta *acl.EnterpriseMeta) (ACLTemplatedPolicies, error) {
	for _, p := range ps {
		if p == nil {
			return nil, errors.New("templated policy is empty")
		}
		if err := p.Check(entMeta); err != nil {
			return nil, err
		}
	}
	return ps.Deduplicate(), nil
}
