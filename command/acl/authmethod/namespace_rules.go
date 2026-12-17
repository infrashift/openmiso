// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package authmethod

import (
	"errors"
	"flag"
	"fmt"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// NamespaceRuleFlags holds the flags that give the namespace rules of an auth
// method. The selector and the bind namespace at the same position make one
// rule.
type NamespaceRuleFlags struct {
	selectors      flags.AppendSliceValue
	bindNamespaces flags.AppendSliceValue
}

// Init adds the flags to fs.
func (f *NamespaceRuleFlags) Init(fs *flag.FlagSet) {
	fs.Var(&f.selectors, "namespace-rule-selector",
		"The selector of a namespace rule. A login matches the rule when the "+
			"selector matches the verified identity attributes. An empty selector "+
			"matches each login. Use the flag one time for each rule, in the order "+
			"of the -namespace-rule-bind-namespace flags.")
	fs.Var(&f.bindNamespaces, "namespace-rule-bind-namespace",
		"The namespace of the token when the namespace rule matches. It can contain "+
			"the identity attributes in the ${name} form. Use the flag one time for "+
			"each rule. The first rule that matches gives the namespace. Only an "+
			"auth method in the namespace default can have namespace rules.")
}

// IsSet reports whether one of the flags has a value.
func (f *NamespaceRuleFlags) IsSet() bool {
	return len(f.selectors) > 0 || len(f.bindNamespaces) > 0
}

// Rules gives the namespace rules of the flags, in the order of the flags. It
// gives an error when the two flags do not occur the same number of times, or
// when a bind namespace is empty.
func (f *NamespaceRuleFlags) Rules() ([]*api.ACLAuthMethodNamespaceRule, error) {
	if len(f.selectors) != len(f.bindNamespaces) {
		return nil, fmt.Errorf("the -namespace-rule-selector flag occurs %d time(s) and the "+
			"-namespace-rule-bind-namespace flag occurs %d time(s): use each flag one time "+
			"for each rule", len(f.selectors), len(f.bindNamespaces))
	}
	rules := make([]*api.ACLAuthMethodNamespaceRule, 0, len(f.selectors))
	for i, selector := range f.selectors {
		if f.bindNamespaces[i] == "" {
			return nil, errors.New("a -namespace-rule-bind-namespace flag is empty")
		}
		rules = append(rules, &api.ACLAuthMethodNamespaceRule{
			Selector:      selector,
			BindNamespace: f.bindNamespaces[i],
		})
	}
	return rules, nil
}
