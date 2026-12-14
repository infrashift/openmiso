// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package create holds the "miso tls ca create" command.
package create

import (
	"errors"
	"flag"
	"fmt"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/tls"
	"github.com/infrashift/openmiso/tlsutil"
)

// New returns the "miso tls ca create" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI                    cli.Ui
	flags                 *flag.FlagSet
	help                  string
	days                  int
	domain                string
	clusterID             string
	constraint            bool
	commonName            string
	additionalConstraints flags.AppendSliceValue
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	// TODO: Think about a -years argument. A year does not always have 365 days.
	c.flags.IntVar(&c.days, "days", 1825, "Number of days the CA is valid for. Defaults to 1825 days (approximately 5 years).")
	c.flags.BoolVar(&c.constraint, "name-constraint", false, "Enables X.509 name constraints for the CA. "+
		"If used, the CA only signs certificates for localhost and the domains specified by -domain and -additional-name-constraint. "+
		"If OpenMiso's UI is served over HTTPS in your deployment, add its DNS name with -additional-constraint. Defaults to false.")
	c.flags.StringVar(&c.domain, "domain", "miso", "The DNS domain of the OpenMiso cluster that agents are configured with. "+
		"Defaults to miso. Only used when -name-constraint is set. "+
		"Additional domains can be passed with -additional-name-constraint.")
	c.flags.StringVar(&c.clusterID, "cluster-id", "", "ID of the OpenMiso cluster. Sets the CA's URI with the SPIFFEID composed of the cluster ID and domain (specified by -domain or 'miso' by default).")
	c.flags.StringVar(&c.commonName, "common-name", "", "Common Name of CA. Defaults to OpenMiso Agent CA.")
	c.flags.Var(&c.additionalConstraints, "additional-name-constraint", "Add name constraints for the CA. Results in rejecting certificates "+
		"for other DNS than specified. Can be used multiple times. Only used in combination with -name-constraint.")
	c.help = flags.Usage(help, c.flags)
}

// Run creates the CA certificate and its private key in the current
// directory. It does not replace a file that exists.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		c.UI.Error(fmt.Sprintf("Failed to parse args: %v", err))
		return 1
	}

	certFileName := fmt.Sprintf("%s-agent-ca.pem", c.domain)
	pkFileName := fmt.Sprintf("%s-agent-ca-key.pem", c.domain)

	if !tls.FileDoesNotExist(certFileName) {
		c.UI.Error(certFileName + " already exists.")
		return 1
	}
	if !tls.FileDoesNotExist(pkFileName) {
		c.UI.Error(pkFileName + " already exists.")
		return 1
	}

	ca, pk, err := tlsutil.GenerateCA(&tlsutil.CAOpts{
		Name: c.commonName, Days: c.days, Domain: c.domain,
		PermittedDNSDomains: c.nameConstraints(), ClusterID: c.clusterID,
	})
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	if err := tls.WriteNewPair(certFileName, []byte(ca), pkFileName, []byte(pk)); err != nil {
		c.UI.Error(err.Error())
		return 1
	}
	c.UI.Output("==> Saved " + certFileName)
	c.UI.Output("==> Saved " + pkFileName)
	return 0
}

// nameConstraints returns the permitted DNS domains of the CA. The list is
// empty when -name-constraint is not set.
func (c *cmd) nameConstraints() []string {
	if !c.constraint {
		return []string{}
	}
	constraints := make([]string, 0, len(c.additionalConstraints)+2)
	constraints = append(constraints, c.additionalConstraints...)
	return append(constraints, c.domain, "localhost")
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const synopsis = "Create a new OpenMiso CA"

const help = `
Usage: miso tls ca create [options]

  Create a new OpenMiso CA:

  $ miso tls ca create
  ==> Saved miso-agent-ca.pem
  ==> Saved miso-agent-ca-key.pem
`
