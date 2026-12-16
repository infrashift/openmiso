// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package login implements the `miso login` command. The command exchanges a
// bearer token for an ACL token and writes the ACL token to a sink file.
package login

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/lib/file"
)

// New returns the `miso login` command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui, openBrowser: startBrowser}
	c.init()
	return c
}

type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string

	bearerToken string

	// flags
	authMethodName string
	authMethodType string

	bearerTokenFile string
	tokenSinkFile   string
	meta            map[string]string

	aws AWSLogin

	// oidcListenAddr is the address that gets the answer of the OIDC provider.
	oidcListenAddr string
	openBrowser    func(ctx context.Context, target string) error // semscope: allow(NASA-P10-09) a test replaces the browser.
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)

	c.flags.StringVar(&c.authMethodName, "method", "",
		"Name of the auth method to login to.")

	c.flags.StringVar(&c.authMethodType, "type", "",
		"Type of the auth method to login to. This field is optional and defaults to no type.")

	c.flags.StringVar(&c.bearerTokenFile, "bearer-token-file", "",
		"Path to a file containing a secret bearer token to use with this auth method.")

	c.flags.StringVar(&c.tokenSinkFile, "token-sink-file", "",
		"The most recent token's SecretID is kept up to date in this file.")

	c.flags.Var((*flags.FlagMapValue)(&c.meta), "meta",
		"Metadata to set on the token, formatted as key=value. This flag "+
			"may be specified multiple times to set multiple meta fields.")
	c.initEnterpriseFlags()

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.aws.flags())
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	flags.Merge(c.flags, c.http.MultiTenancyFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run runs the command with the given arguments and returns the exit code.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}
	if len(c.flags.Args()) > 0 {
		c.UI.Error("Should have no non-flag arguments.")
		return 1
	}

	if c.authMethodName == "" {
		c.UI.Error("Missing required '-method' flag")
		return 1
	}
	if c.tokenSinkFile == "" {
		c.UI.Error("Missing required '-token-sink-file' flag")
		return 1
	}

	return c.login()
}

// bearerTokenLogin exchanges the bearer token for an ACL token. It writes
// the SecretID of the ACL token to the sink file.
func (c *cmd) bearerTokenLogin() int {
	if !c.readBearerToken() {
		return 1
	}

	client, ok := c.clientWithoutToken()
	if !ok {
		return 1
	}

	// Do the login.
	req := &api.ACLLoginParams{
		AuthMethod:  c.authMethodName,
		BearerToken: c.bearerToken,
		Meta:        c.meta,
	}
	tok, _, err := client.ACL().Login(req, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error logging in: %s", err))
		return 1
	}

	if err := c.writeToSink(tok); err != nil {
		c.UI.Error(fmt.Sprintf("Error writing token to file sink: %s", err))
		return 1
	}

	return 0
}

// clientWithoutToken makes a client that sends no ACL token with the login. It
// shows an error and returns false if it fails.
func (c *cmd) clientWithoutToken() (*api.Client, bool) {
	if err := c.http.SetToken(""); err != nil {
		c.UI.Error(fmt.Sprintf("Error clearing the ACL token: %s", err))
		return nil, false
	}
	if err := c.http.SetTokenFile(""); err != nil {
		c.UI.Error(fmt.Sprintf("Error clearing the ACL token file: %s", err))
		return nil, false
	}
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return nil, false
	}
	return client, true
}

// readBearerToken sets c.bearerToken from the AWS credentials or from the
// bearer token file. It shows an error and returns false if it fails.
func (c *cmd) readBearerToken() bool {
	if err := c.aws.checkFlags(); err != nil {
		c.UI.Error(err.Error())
		return false
	}

	switch {
	case c.aws.autoBearerToken:
		if c.bearerTokenFile != "" {
			c.UI.Error("Cannot use '-bearer-token-file' flag with '-aws-auto-bearer-token'")
			return false
		}
		token, err := c.aws.createAWSBearerToken()
		if err != nil {
			c.UI.Error(fmt.Sprintf("Error with aws-iam auth method: %s", err))
			return false
		}
		c.bearerToken = token
	case c.bearerTokenFile == "":
		c.UI.Error("Missing required '-bearer-token-file' flag")
		return false
	default:
		data, err := os.ReadFile(c.bearerTokenFile)
		if err != nil {
			c.UI.Error(err.Error())
			return false
		}
		c.bearerToken = strings.TrimSpace(string(data))
		if c.bearerToken == "" {
			c.UI.Error(fmt.Sprintf("No bearer token found in %s", c.bearerTokenFile))
			return false
		}
	}
	return true
}

// writeToSink writes the SecretID of tok to the sink file. The SecretID is a
// secret, so the file gets the mode 0o600.
func (c *cmd) writeToSink(tok *api.ACLToken) error {
	payload := []byte(tok.SecretID)
	return file.WriteAtomicWithPerms(c.tokenSinkFile, payload, 0o755, 0o600)
}

// Synopsis returns a short description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const synopsis = "Login to OpenMiso using an auth method"

const help = `
Usage: miso login [options]

  The login command will exchange the provided third party credentials with the
  requested auth method for a newly minted OpenMiso ACL token. The companion
  command 'miso logout' should be used to destroy any tokens created this way
  to avoid a resource leak.

  Log in with a bearer token:

      $ miso login -method=kube -bearer-token-file=token.jwt -token-sink-file=miso.token

  Log in with a browser and an OIDC provider:

      $ miso login -method=sso -type=oidc -token-sink-file=miso.token
`

// initEnterpriseFlags adds the flags of the OIDC login (ADR-0029).
func (c *cmd) initEnterpriseFlags() {
	c.flags.StringVar(&c.oidcListenAddr, "oidc-callback-listen-addr", "localhost:8550",
		"The address that gets the answer of the provider for '-type=oidc'. The auth method "+
			"must allow the redirect URI http://<address>/oidc/callback.")
}

// login logs in with the browser for the type oidc, and with the bearer token for
// the other types.
func (c *cmd) login() int {
	if c.authMethodType == "oidc" {
		return c.oidcLogin()
	}
	return c.bearerTokenLogin()
}
