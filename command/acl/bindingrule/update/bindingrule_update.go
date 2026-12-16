// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package bindingruleupdate holds the `miso acl binding-rule update` command.
package bindingruleupdate

import (
	"flag"
	"fmt"
	"strings"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/acl"
	"github.com/infrashift/openmiso/command/acl/bindingrule"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the command. The command writes its output to ui.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string

	ruleID string

	description string
	selector    string
	bindType    string
	bindName    string
	bindVars    []string

	noMerge  bool
	showMeta bool
	format   string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(
		&c.showMeta,
		"meta",
		false,
		"Indicates that binding rule metadata such "+
			"as the raft indices should be shown for each entry.",
	)

	c.flags.StringVar(
		&c.ruleID,
		"id",
		"",
		"The ID of the binding rule to update. "+
			"It may be specified as a unique ID prefix but will error if the prefix "+
			"matches multiple binding rule IDs",
	)

	c.initRuleFlags()

	c.flags.BoolVar(
		&c.noMerge,
		"no-merge",
		false,
		"Do not merge the current binding rule "+
			"information with what is provided to the command. Instead overwrite all fields "+
			"with the exception of the binding rule ID which is immutable.",
	)

	c.flags.StringVar(
		&c.format,
		"format",
		bindingrule.PrettyFormat,
		fmt.Sprintf("Output format {%s}", strings.Join(bindingrule.GetSupportedFormats(), "|")),
	)

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	flags.Merge(c.flags, c.http.MultiTenancyFlags())
	c.help = flags.Usage(help, c.flags)
}

// initRuleFlags adds the flags for the editable fields of the binding rule.
func (c *cmd) initRuleFlags() {
	c.flags.StringVar(
		&c.description,
		"description",
		"",
		"A description of the binding rule.",
	)
	c.flags.StringVar(
		&c.selector,
		"selector",
		"",
		"Selector is an expression that matches against verified identity "+
			"attributes returned from the auth method during login.",
	)
	c.flags.StringVar(
		&c.bindType,
		"bind-type",
		string(api.BindingRuleBindTypeService),
		"Type of binding to perform (\"service\", \"node\", \"role\" or \"templated-policy\").",
	)
	c.flags.StringVar(
		&c.bindName,
		"bind-name",
		"",
		"Name to bind on match. Can use ${var} interpolation. "+
			"This flag is required.",
	)
	c.flags.Var((*flags.AppendSliceValue)(&c.bindVars), "bind-vars", "Variable of the "+
		"templated policy. Only for the bind type \"templated-policy\". Format is "+
		"VARIABLE:VALUE. The value can use ${var} interpolation.")
}

func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	if c.ruleID == "" {
		c.UI.Error("Cannot update a binding rule without specifying the -id parameter")
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	// Read the current binding rule in the two modes. Then the command can
	// show a clear error if the binding rule does not exist.
	currentRule, ok := c.readCurrentRule(client)
	if !ok {
		return 1
	}

	bindVars, err := acl.ExtractTemplateVariables(c.bindVars)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	var rule *api.ACLBindingRule
	if c.noMerge {
		if !c.checkReplaceFlags() {
			return 1
		}
		rule = c.replaceRule(currentRule)
		rule.BindVars = bindVars
	} else {
		rule = c.mergeRule(currentRule)
		mergeBindVars(rule, bindVars, isFlagSet(c.flags, "bind-name"))
	}

	updated, _, err := client.ACL().BindingRuleUpdate(rule, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error updating binding rule %q: %v", rule.ID, err))
		return 1
	}

	return c.printRule(updated)
}

// readCurrentRule reads the binding rule with the ID or the unique ID prefix
// of the -id flag. If it cannot read the rule, it shows an error and returns
// false.
func (c *cmd) readCurrentRule(client *api.Client) (*api.ACLBindingRule, bool) {
	ruleID, err := acl.GetBindingRuleIDFromPartial(client, c.ruleID)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error determining binding rule ID: %v", err))
		return nil, false
	}

	currentRule, _, err := client.ACL().BindingRuleRead(ruleID, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error when retrieving current binding rule: %v", err))
		return nil, false
	}
	if currentRule == nil {
		c.UI.Error(fmt.Sprintf("Binding rule not found with ID %q", ruleID))
		return nil, false
	}
	return currentRule, true
}

// checkReplaceFlags shows an error and returns false if the user did not set
// a flag that the `-no-merge` mode requires.
func (c *cmd) checkReplaceFlags() bool {
	switch {
	case c.bindType == "":
		c.UI.Error("Missing required '-bind-type' flag")
		c.UI.Error(c.Help())
		return false
	case c.bindName == "":
		c.UI.Error("Missing required '-bind-name' flag")
		c.UI.Error(c.Help())
		return false
	}
	return true
}

// replaceRule makes a new binding rule from the flags only. It keeps the ID
// and the auth method of the current rule, because they do not change.
func (c *cmd) replaceRule(currentRule *api.ACLBindingRule) *api.ACLBindingRule {
	return &api.ACLBindingRule{
		ID:          currentRule.ID,
		AuthMethod:  currentRule.AuthMethod,
		Description: c.description,
		BindType:    api.BindingRuleBindType(c.bindType),
		BindName:    c.bindName,
		Selector:    c.selector,
	}
}

// mergeRule puts the values of the flags that the user set into the current
// binding rule.
func (c *cmd) mergeRule(rule *api.ACLBindingRule) *api.ACLBindingRule {
	if c.description != "" {
		rule.Description = c.description
	}
	// The -bind-type flag has a default value. Use it only if the user set
	// the flag. Then the current bind type stays the same.
	if c.bindType != "" && isFlagSet(c.flags, "bind-type") {
		rule.BindType = api.BindingRuleBindType(c.bindType)
	}
	if c.bindName != "" {
		rule.BindName = c.bindName
	}
	if isFlagSet(c.flags, "selector") {
		rule.Selector = c.selector // An empty selector is valid.
	}
	return rule
}

// mergeBindVars puts the variables of the flags into rule. The current variables
// stay only while the rule keeps its template.
func mergeBindVars(rule *api.ACLBindingRule, bindVars *api.ACLTemplatedPolicyVariables, newName bool) {
	if bindVars != nil || newName || rule.BindType != api.BindingRuleBindTypeTemplatedPolicy {
		rule.BindVars = bindVars
	}
}

// printRule shows the binding rule in the output format. It returns the exit
// code.
func (c *cmd) printRule(rule *api.ACLBindingRule) int {
	formatter, err := bindingrule.NewFormatter(c.format, c.showMeta)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	out, err := formatter.FormatBindingRule(rule)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}
	if out != "" {
		c.UI.Info(out)
	}

	return 0
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

// isFlagSet returns true if the user set the named flag on the command line.
func isFlagSet(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

const (
	synopsis = "Update an ACL binding rule"
	help     = `
Usage: miso acl binding-rule update -id ID [options]

  Updates a binding rule. By default it will merge the binding rule
  information with its current state so that you do not have to provide all
  parameters. This behavior can be disabled by passing -no-merge.

  Update all editable fields of the binding rule:

    $ miso acl binding-rule update \
          -id=43cb72df-9c6f-4315-ac8a-01a9d98155ef \
          -description="new description" \
          -bind-type=role \
          -bind-name='k8s-${serviceaccount.name}' \
          -selector='serviceaccount.namespace==default and serviceaccount.name==web'
`
)
