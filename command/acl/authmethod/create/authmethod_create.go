// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package authmethodcreate gives the `acl auth-method create` command.
package authmethodcreate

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

// New returns the `acl auth-method create` command.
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

	authMethodType string
	name           string
	displayName    string
	description    string
	maxTokenTTL    time.Duration
	tokenLocality  string
	config         string

	k8sHost              string
	k8sCACert            string
	k8sServiceAccountJWT string

	namespaceRules authmethod.NamespaceRuleFlags

	showMeta bool
	format   string

	testStdin io.Reader
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)

	c.initMethodFlags()
	c.initK8sFlags()
	c.flags.StringVar(
		&c.format,
		"format",
		authmethod.PrettyFormat,
		fmt.Sprintf("Output format {%s}", strings.Join(authmethod.GetSupportedFormats(), "|")),
	)
	c.flags.StringVar(
		&c.config,
		"config",
		"",
		"The configuration for the auth method. Must be JSON. May be prefixed with '@' "+
			"to indicate that the value is a file path to load the config from. '-' may also be "+
			"given to indicate that the config is available on stdin",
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
		&c.authMethodType,
		"type",
		"",
		"The new auth method's type. This flag is required.",
	)
	c.flags.StringVar(
		&c.name,
		"name",
		"",
		"The new auth method's name. This flag is required.",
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

// setNamespaceRules sets the namespace rules of the auth method from the
// flags.
func (c *cmd) setNamespaceRules(method *api.ACLAuthMethod) error {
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

	if c.authMethodType == "" {
		c.UI.Error("Missing required '-type' flag")
		c.UI.Error(c.Help())
		return 1
	}
	if c.name == "" {
		c.UI.Error("Missing required '-name' flag")
		c.UI.Error(c.Help())
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	newAuthMethod, ok := c.newAuthMethod()
	if !ok {
		return 1
	}

	method, _, err := client.ACL().AuthMethodCreate(newAuthMethod, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to create new auth method: %v", err))
		return 1
	}

	return c.output(method)
}

// newAuthMethod makes the auth method from the flags. If a flag is not
// correct, it shows an error and ok is false.
func (c *cmd) newAuthMethod() (method *api.ACLAuthMethod, ok bool) {
	method = &api.ACLAuthMethod{
		Type:          c.authMethodType,
		Name:          c.name,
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
		if !c.loadConfig(method) {
			return nil, false
		}
		return method, true
	}

	// The `-config` flag gives the full configuration. The `kubernetes`
	// flags are necessary only when the `-config` flag is empty.
	if c.authMethodType == "kubernetes" && !c.setK8sConfig(method) {
		return nil, false
	}
	return method, true
}

// loadConfig reads the `-config` flag into the configuration of the auth
// method. If it cannot, it shows an error and returns false.
func (c *cmd) loadConfig(method *api.ACLAuthMethod) bool {
	if c.k8sHost != "" || c.k8sCACert != "" || c.k8sServiceAccountJWT != "" {
		c.UI.Error("Cannot use command line arguments with '-config' flags")
		return false
	}
	data, err := helpers.LoadDataSource(c.config, c.testStdin)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error loading configuration file: %v", err))
		return false
	}
	if err := json.Unmarshal([]byte(data), &method.Config); err != nil {
		c.UI.Error(fmt.Sprintf("Error parsing JSON configuration file: %v", err))
		return false
	}
	return true
}

// setK8sConfig sets the configuration of a `kubernetes` auth method from
// the `kubernetes` flags. If a flag is not correct, it shows an error and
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

	caCert, err := helpers.LoadDataSource(c.k8sCACert, c.testStdin)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Invalid '-kubernetes-ca-cert' value: %v", err))
		return false
	}
	if caCert == "" {
		c.UI.Error("Kubernetes CA Cert is empty")
		return false
	}

	method.Config = map[string]interface{}{
		"Host":              c.k8sHost,
		"CACert":            caCert,
		"ServiceAccountJWT": c.k8sServiceAccountJWT,
	}
	return true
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

const synopsis = "Create an ACL auth method"

const help = `
Usage: miso acl auth-method create -name NAME -type TYPE [options]

  Create a new auth method:

    $ miso acl auth-method create -type "kubernetes" \
                            -name "my-k8s" \
                            -description "This is an example kube method" \
                            -kubernetes-host "https://apiserver.example.com:8443" \
                            -kubernetes-ca-cert @/path/to/kube.ca.crt \
                            -kubernetes-service-account-jwt "JWT_CONTENTS"

  Put the tokens of a jwt auth method in the namespace of a claim, and the
  other tokens in the namespace "apps":

    $ miso acl auth-method create -type "jwt" \
                            -name "workloads" \
                            -config @/path/to/jwt-config.json \
                            -namespace-rule-selector 'value.namespace != ""' \
                            -namespace-rule-bind-namespace '${value.namespace}' \
                            -namespace-rule-selector '' \
                            -namespace-rule-bind-namespace 'apps'
`
