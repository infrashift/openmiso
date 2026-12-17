// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package authmethodupdate gives the `acl auth-method update` command.
package authmethodupdate

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/acl/authmethod"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/helpers"
)

// New returns the `acl auth-method update` command.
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

	name string

	displayName   string
	description   string
	maxTokenTTL   time.Duration
	tokenLocality string
	config        string

	k8sHost              string
	k8sCACert            string
	k8sServiceAccountJWT string

	namespaceRules authmethod.NamespaceRuleFlags

	noMerge  bool
	showMeta bool
	format   string

	testStdin io.Reader
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)

	c.initMethodFlags()
	c.initK8sFlags()

	c.flags.BoolVar(&c.noMerge, "no-merge", false, "Do not merge the current auth method "+
		"information with what is provided to the command. Instead overwrite all fields "+
		"with the exception of the name which is immutable.")

	c.flags.StringVar(
		&c.format,
		"format",
		authmethod.PrettyFormat,
		fmt.Sprintf("Output format {%s}", strings.Join(authmethod.GetSupportedFormats(), "|")),
	)

	c.namespaceRules.Init(c.flags)

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	flags.Merge(c.flags, c.http.MultiTenancyFlags())
	c.help = flags.Usage(help, c.flags)
}

// initMethodFlags adds the flags for the general fields of the auth method.
func (c *cmd) initMethodFlags() {
	c.flags.BoolVar(
		&c.showMeta,
		"meta",
		false,
		"Indicates that auth method metadata such "+
			"as the raft indices should be shown for each entry.",
	)

	c.flags.StringVar(
		&c.name,
		"name",
		"",
		"The auth method name.",
	)

	c.flags.StringVar(
		&c.displayName,
		"display-name",
		"",
		"An optional name to use instead of the name when displaying this auth method in a UI.",
	)

	c.flags.StringVar(
		&c.description,
		"description",
		"",
		"A description of the auth method.",
	)

	c.flags.DurationVar(
		&c.maxTokenTTL,
		"max-token-ttl",
		0,
		"Duration of time all tokens created by this auth method should be valid for",
	)
	c.flags.StringVar(
		&c.tokenLocality,
		"token-locality",
		"",
		"Defines the kind of token that this auth method should produce. "+
			"This can be either 'local' or 'global'. If empty the value of 'local' is assumed.",
	)

	c.flags.StringVar(
		&c.config,
		"config",
		"",
		"The configuration for the auth method. Must be JSON. The config is updated as one field. "+
			"May be prefixed with '@' to indicate that the value is a file path to load the config from. "+
			"'-' may also be given to indicate that the config are available on stdin. ",
	)
}

// initK8sFlags adds the flags for the `kubernetes` auth method type.
func (c *cmd) initK8sFlags() {
	c.flags.StringVar(
		&c.k8sHost,
		"kubernetes-host",
		"",
		"Address of the Kubernetes API server. This flag is required for type=kubernetes.",
	)
	c.flags.StringVar(
		&c.k8sCACert,
		"kubernetes-ca-cert",
		"",
		"PEM encoded CA cert for use by the TLS client used to talk with the "+
			"Kubernetes API. May be prefixed with '@' to indicate that the "+
			"value is a file path to load the cert from. "+
			"This flag is required for type=kubernetes.",
	)
	c.flags.StringVar(
		&c.k8sServiceAccountJWT,
		"kubernetes-service-account-jwt",
		"",
		"A Kubernetes service account JWT used to access the TokenReview API to "+
			"validate other JWTs during login. "+
			"This flag is required for type=kubernetes.",
	)
}

// setNamespaceRules puts the namespace rules of the flags in the auth method,
// in place of its rules. If no flag has a value, the rules do not change.
func (c *cmd) setNamespaceRules(method *api.ACLAuthMethod) error {
	if !c.namespaceRules.IsSet() {
		return nil
	}
	rules, err := c.namespaceRules.Rules()
	if err != nil {
		return err
	}
	method.NamespaceRules = rules
	return nil
}

func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	if c.name == "" {
		c.UI.Error("Cannot update an auth method without specifying the -name parameter")
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	// Get the current auth method first. Both update modes use its
	// immutable fields.
	currentAuthMethod, _, err := client.ACL().AuthMethodRead(c.name, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error when retrieving current auth method: %v", err))
		return 1
	}
	if currentAuthMethod == nil {
		c.UI.Error(fmt.Sprintf("Auth method not found with name %q", c.name))
		return 1
	}

	if !c.loadCACert() {
		return 1
	}

	var method *api.ACLAuthMethod
	var ok bool
	if c.noMerge {
		method, ok = c.replaceAuthMethod(currentAuthMethod)
	} else {
		method, ok = c.mergeAuthMethod(currentAuthMethod)
	}
	if !ok {
		return 1
	}

	method, _, err = client.ACL().AuthMethodUpdate(method, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error updating auth method %q: %v", c.name, err))
		return 1
	}

	return c.output(method)
}

// loadCACert reads the `-kubernetes-ca-cert` flag, if the flag has a value.
// If it cannot, it shows an error and returns false.
func (c *cmd) loadCACert() bool {
	if c.k8sCACert == "" {
		return true
	}
	caCert, err := helpers.LoadDataSource(c.k8sCACert, c.testStdin)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Invalid '-kubernetes-ca-cert' value: %v", err))
		return false
	}
	if caCert == "" {
		c.UI.Error("Kubernetes CA Cert is empty")
		return false
	}
	c.k8sCACert = caCert
	return true
}

// replaceAuthMethod makes a new auth method from the flags. It keeps only
// the name and the type of the current auth method. If a flag is not
// correct, it shows an error and ok is false.
func (c *cmd) replaceAuthMethod(current *api.ACLAuthMethod) (method *api.ACLAuthMethod, ok bool) {
	method = &api.ACLAuthMethod{
		Name:          current.Name,
		Type:          current.Type,
		DisplayName:   c.displayName,
		Description:   c.description,
		TokenLocality: c.tokenLocality,
	}
	if c.maxTokenTTL > 0 {
		method.MaxTokenTTL = c.maxTokenTTL
	}

	if err := c.setNamespaceRules(method); err != nil {
		c.UI.Error(err.Error())
		return nil, false
	}

	if c.config != "" {
		method.Config, ok = c.loadConfig()
		if !ok {
			return nil, false
		}
		return method, true
	}

	// The `-config` flag gives the full configuration. The `kubernetes`
	// flags are necessary only when the `-config` flag is empty.
	if current.Type == "kubernetes" && !c.setK8sConfig(method) {
		return nil, false
	}
	return method, true
}

// mergeAuthMethod changes a copy of the current auth method with the flags
// that have a value. If a flag is not correct, it shows an error and ok is false.
func (c *cmd) mergeAuthMethod(current *api.ACLAuthMethod) (method *api.ACLAuthMethod, ok bool) {
	methodCopy := *current
	method = &methodCopy
	if c.description != "" {
		method.Description = c.description
	}
	if c.displayName != "" {
		method.DisplayName = c.displayName
	}
	if c.maxTokenTTL > 0 {
		method.MaxTokenTTL = c.maxTokenTTL
	}
	if c.tokenLocality != "" {
		method.TokenLocality = c.tokenLocality
	}
	if err := c.setNamespaceRules(method); err != nil {
		c.UI.Error(err.Error())
		return nil, false
	}
	if c.config != "" {
		// Do not try a deep merge. The new config replaces the current config.
		method.Config, ok = c.loadConfig()
		if !ok {
			return nil, false
		}
	}
	if method.Config == nil {
		method.Config = map[string]interface{}{}
	}
	if current.Type == "kubernetes" {
		c.mergeK8sConfig(method.Config)
	}
	return method, true
}

// loadConfig reads the `-config` flag. If it cannot, it shows an error and
// ok is false.
func (c *cmd) loadConfig() (config map[string]interface{}, ok bool) {
	if c.k8sHost != "" || c.k8sCACert != "" || c.k8sServiceAccountJWT != "" {
		c.UI.Error("Cannot use command line arguments with '-config' flag")
		return nil, false
	}
	data, err := helpers.LoadDataSource(c.config, c.testStdin)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error loading configuration file: %v", err))
		return nil, false
	}
	if err := json.Unmarshal([]byte(data), &config); err != nil {
		c.UI.Error(fmt.Sprintf("Error parsing JSON for auth method config: %v", err))
		return nil, false
	}
	return config, true
}

// setK8sConfig sets the configuration of a `kubernetes` auth method from
// the `kubernetes` flags. If a flag is not set, it shows an error and
// returns false.
func (c *cmd) setK8sConfig(method *api.ACLAuthMethod) bool {
	switch {
	case c.k8sHost == "":
		c.UI.Error("Missing required '-kubernetes-host' flag")
		return false
	case c.k8sCACert == "":
		c.UI.Error("Missing required '-kubernetes-ca-cert' flag")
		return false
	case c.k8sServiceAccountJWT == "":
		c.UI.Error("Missing required '-kubernetes-service-account-jwt' flag")
		return false
	}

	method.Config = map[string]interface{}{
		"Host":              c.k8sHost,
		"CACert":            c.k8sCACert,
		"ServiceAccountJWT": c.k8sServiceAccountJWT,
	}
	return true
}

// mergeK8sConfig puts each `kubernetes` flag that has a value into the
// configuration.
func (c *cmd) mergeK8sConfig(config map[string]interface{}) {
	if c.k8sHost != "" {
		config["Host"] = c.k8sHost
	}
	if c.k8sCACert != "" {
		config["CACert"] = c.k8sCACert
	}
	if c.k8sServiceAccountJWT != "" {
		config["ServiceAccountJWT"] = c.k8sServiceAccountJWT
	}
}

// output shows the auth method in the format of the `-format` flag. It
// returns the exit code.
func (c *cmd) output(method *api.ACLAuthMethod) int {
	formatter, err := authmethod.NewFormatter(c.format, c.showMeta)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	out, err := formatter.FormatAuthMethod(method)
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

const (
	synopsis = "Update an ACL auth method"
	help     = `
Usage: miso acl auth-method update -name NAME [options]

  Updates an auth method. By default it will merge the auth method
  information with its current state so that you do not have to provide all
  parameters. This behavior can be disabled by passing -no-merge.

  Update all editable fields of the auth method:

    $ miso acl auth-method update -name "my-k8s" \
                            -description "new description" \
                            -kubernetes-host "https://new-apiserver.example.com:8443" \
                            -kubernetes-ca-cert @/path/to/new-kube.ca.crt \
                            -kubernetes-service-account-jwt "NEW_JWT_CONTENTS"

  Replace the namespace rules of the auth method. The flags give the full
  list of rules. Without the flags, the rules do not change:

    $ miso acl auth-method update -name "workloads" \
                            -namespace-rule-selector 'value.team == "a"' \
                            -namespace-rule-bind-namespace 'team-a'
`
)
