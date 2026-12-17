// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package create holds the "miso tls cert create" command.
package create

import (
	"crypto"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/tls"
	"github.com/infrashift/openmiso/tlsutil"
)

// New returns the "miso tls cert create" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI          cli.Ui
	flags       *flag.FlagSet
	ca          string
	key         string
	server      bool
	client      bool
	cli         bool
	dc          string
	days        int
	domain      string
	help        string
	node        string
	dnsnames    flags.AppendSliceValue
	ipaddresses flags.AppendSliceValue
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.ca, "ca", "#DOMAIN#-agent-ca.pem", "Provide path to the ca. Defaults to #DOMAIN#-agent-ca.pem.")
	c.flags.StringVar(&c.key, "key", "#DOMAIN#-agent-ca-key.pem", "Provide path to the key. Defaults to #DOMAIN#-agent-ca-key.pem.")
	c.flags.BoolVar(&c.server, "server", false, "Generate server certificate.")
	c.flags.BoolVar(&c.client, "client", false, "Generate client certificate.")
	c.flags.StringVar(&c.node, "node", "", "When generating a server cert and this is set an additional dns name is included of the form <node>.server.<datacenter>.<domain>.")
	c.flags.BoolVar(&c.cli, "cli", false, "Generate cli certificate.")
	c.flags.IntVar(&c.days, "days", 365, "Provide number of days the certificate is valid for from now on. Defaults to 1 year.")
	c.flags.StringVar(&c.dc, "dc", "dc1", "Provide the datacenter. Matters only for -server certificates. Defaults to dc1.")
	c.flags.StringVar(&c.domain, "domain", "miso", "Provide the domain. Matters only for -server certificates.")
	c.flags.Var(&c.dnsnames, "additional-dnsname", "Provide an additional dnsname for Subject Alternative Names. "+
		"localhost is always included. This flag may be provided multiple times.")
	c.flags.Var(&c.ipaddresses, "additional-ipaddress", "Provide an additional ipaddress for Subject Alternative Names. "+
		"127.0.0.1 is always included. This flag may be provided multiple times.")
	c.help = flags.Usage(help, c.flags)
}

// Run creates a certificate and its private key in the current directory.
// The CA signs the certificate. Run does not replace a file that exists.
func (c *cmd) Run(args []string) int {
	if code, ok := c.parse(args); !ok {
		return code
	}
	if !c.check() {
		return 1
	}
	profile, ok := c.profile()
	if !ok {
		return 1
	}
	certFileName, pkFileName, ok := freeFileNames(profile.prefix)
	if !ok {
		c.UI.Error("Could not find a filename that doesn't already exist")
		return 1
	}
	caPEM, signer, ok := c.loadCA()
	if !ok {
		return 1
	}
	pub, priv, err := tlsutil.GenerateCert(&tlsutil.CertOpts{
		Signer: signer, CA: caPEM, Name: profile.name, Days: c.days,
		DNSNames: profile.dnsNames, IPAddresses: profile.ipAddresses, ExtKeyUsage: profile.extKeyUsage,
	})
	if err == nil {
		err = tlsutil.Verify(caPEM, pub, profile.name)
	}
	if err == nil {
		err = tls.WriteNewPair(certFileName, []byte(pub), pkFileName, []byte(priv))
	}
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}
	c.UI.Output("==> Saved " + certFileName)
	c.UI.Output("==> Saved " + pkFileName)
	return 0
}

// parse parses the flags. When it returns false, Run must stop and return
// the code.
func (c *cmd) parse(args []string) (int, bool) {
	err := c.flags.Parse(args)
	if err == nil {
		return 0, true
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0, false
	}
	c.UI.Error(fmt.Sprintf("Failed to parse args: %v", err))
	return 1, false
}

// check shows an error and returns false when the flags are not valid.
func (c *cmd) check() bool {
	kinds := 0
	for _, set := range []bool{c.server, c.client, c.cli} {
		if set {
			kinds++
		}
	}
	switch {
	case c.ca == "":
		c.UI.Error("Please provide the ca")
	case c.key == "":
		c.UI.Error("Please provide the key")
	case kinds != 1:
		c.UI.Error("Please provide either -server, -client, or -cli")
	case c.node != "" && !c.server:
		c.UI.Error("-node requires -server")
	default:
		return true
	}
	return false
}

// certProfile holds the parts of a certificate that its kind sets.
type certProfile struct {
	name        string
	prefix      string
	dnsNames    []string
	ipAddresses []net.IP
	extKeyUsage []x509.ExtKeyUsage
}

// profile returns the certificate profile of the -server, -client or -cli
// flag. It shows an error and returns false when an additional IP address
// is not valid.
func (c *cmd) profile() (certProfile, bool) {
	var p certProfile
	for _, d := range c.dnsnames {
		if d != "" {
			p.dnsNames = append(p.dnsNames, strings.TrimSpace(d))
		}
	}
	for _, i := range c.ipaddresses {
		if i == "" {
			continue
		}
		ip := net.ParseIP(strings.TrimSpace(i))
		if ip == nil {
			c.UI.Error(fmt.Sprintf("Invalid IP address for -additional-ipaddress: %q", i))
			return p, false
		}
		p.ipAddresses = append(p.ipAddresses, ip)
	}
	localIP := net.ParseIP("127.0.0.1")
	switch {
	case c.server:
		p.name = fmt.Sprintf("server.%s.%s", c.dc, c.domain)
		if c.node != "" {
			p.dnsNames = append(p.dnsNames, fmt.Sprintf("%s.server.%s.%s", c.node, c.dc, c.domain))
		}
		p.dnsNames = append(p.dnsNames, p.name, "localhost")
		p.ipAddresses = append(p.ipAddresses, localIP)
		p.extKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
		p.prefix = fmt.Sprintf("%s-server-%s", c.dc, c.domain)
	case c.client:
		p.name = fmt.Sprintf("client.%s.%s", c.dc, c.domain)
		p.dnsNames = append(p.dnsNames, p.name, "localhost")
		p.ipAddresses = append(p.ipAddresses, localIP)
		p.extKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}
		p.prefix = fmt.Sprintf("%s-client-%s", c.dc, c.domain)
	case c.cli:
		// A CLI certificate keeps the additional DNS names, as it keeps the
		// additional IP addresses.
		p.name = fmt.Sprintf("cli.%s.%s", c.dc, c.domain)
		p.dnsNames = append(p.dnsNames, p.name, "localhost")
		p.prefix = fmt.Sprintf("%s-cli-%s", c.dc, c.domain)
	default:
		c.UI.Error("Neither client, cli nor server - should not happen")
		return p, false
	}
	return p, true
}

// maxFileIndex is the largest index that freeFileNames tries.
const maxFileIndex = 10000

// freeFileNames returns the first pair of certificate and key file names
// with the prefix that do not exist. It returns false when all the names
// up to maxFileIndex exist.
func freeFileNames(prefix string) (certFile, keyFile string, ok bool) {
	for i := 0; i <= maxFileIndex; i++ {
		certFile = fmt.Sprintf("%s-%d.pem", prefix, i)
		keyFile = fmt.Sprintf("%s-%d-key.pem", prefix, i)
		if tls.FileDoesNotExist(certFile) && tls.FileDoesNotExist(keyFile) {
			return certFile, keyFile, true
		}
	}
	return "", "", false
}

// serverWarning is the warning that Run shows before it creates a server
// certificate.
const serverWarning = `==> WARNING: Server Certificates grants authority to become a
    server and access all state in the cluster including root keys
    and all ACL tokens. Do not distribute them to production hosts
    that are not server nodes. Store them as securely as CA keys.`

// loadCA reads the CA certificate and the CA key. It returns the PEM text
// of the certificate and the signer of the key. It shows an error and
// returns false when it cannot read or parse a file.
func (c *cmd) loadCA() (string, crypto.Signer, bool) {
	caFile := strings.Replace(c.ca, "#DOMAIN#", c.domain, 1)
	keyFile := strings.Replace(c.key, "#DOMAIN#", c.domain, 1)
	cert, err := os.ReadFile(filepath.Clean(caFile))
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error reading CA: %s", err))
		return "", nil, false
	}
	key, err := os.ReadFile(filepath.Clean(keyFile))
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error reading CA key: %s", err))
		return "", nil, false
	}
	if c.server {
		c.UI.Info(serverWarning)
	}
	c.UI.Info("==> Using " + caFile + " and " + keyFile)

	signer, err := tlsutil.ParseSigner(string(key))
	if err != nil {
		c.UI.Error(err.Error())
		return "", nil, false
	}
	return string(cert), signer, true
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const synopsis = "Create a new certificate"

const help = `
Usage: miso tls cert create [options]

  Create a new certificate

  $ miso tls cert create -server
  ==> WARNING: Server Certificates grants authority to become a
      server and access all state in the cluster including root keys
      and all ACL tokens. Do not distribute them to production hosts
      that are not server nodes. Store them as securely as CA keys.
  ==> Using miso-agent-ca.pem and miso-agent-ca-key.pem
  ==> Saved dc1-server-miso-0.pem
  ==> Saved dc1-server-miso-0-key.pem
  $ miso tls cert create -client
  ==> Using miso-agent-ca.pem and miso-agent-ca-key.pem
  ==> Saved dc1-client-miso-0.pem
  ==> Saved dc1-client-miso-0-key.pem
`
