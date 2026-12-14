// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package flags

import (
	"flag"
	"os"
	"strings"

	"github.com/infrashift/openmiso/api"
)

// HTTPFlags holds the flags that tell a command how to connect to the HTTP
// API of an agent.
type HTTPFlags struct {
	// client api flags
	address       StringValue
	token         StringValue
	tokenFile     StringValue
	caFile        StringValue
	caPath        StringValue
	certFile      StringValue
	keyFile       StringValue
	tlsServerName StringValue

	// server flags
	datacenter StringValue
	stale      BoolValue

	// multi-tenancy flags
	namespace StringValue
	partition StringValue
}

// ClientFlags returns the flags of the address, the token and the TLS
// settings of the client.
func (f *HTTPFlags) ClientFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.Var(&f.address, "http-addr",
		"The `address` and port of the OpenMiso HTTP agent. The value can be an IP "+
			"address or DNS address, but it must also include the port. This can "+
			"also be specified via the MISO_HTTP_ADDR environment variable. The "+
			"default value is http://127.0.0.1:8500. The scheme can also be set to "+
			"HTTPS by setting the environment variable MISO_HTTP_SSL=true.")
	fs.Var(&f.token, "token",
		"ACL token to use in the request. This can also be specified via the "+
			"MISO_HTTP_TOKEN environment variable. If unspecified, the query will "+
			"default to the token of the OpenMiso agent at the HTTP address.")
	fs.Var(&f.tokenFile, "token-file",
		"File containing the ACL token to use in the request instead of one specified "+
			"via the -token argument or MISO_HTTP_TOKEN environment variable. "+
			"This can also be specified via the MISO_HTTP_TOKEN_FILE environment variable.")
	fs.Var(&f.caFile, "ca-file",
		"Path to a CA file to use for TLS when communicating with OpenMiso. This "+
			"can also be specified via the MISO_CACERT environment variable.")
	fs.Var(&f.caPath, "ca-path",
		"Path to a directory of CA certificates to use for TLS when communicating "+
			"with OpenMiso. This can also be specified via the MISO_CAPATH environment variable.")
	fs.Var(&f.certFile, "client-cert",
		"Path to a client cert file to use for TLS when 'verify_incoming' is enabled. This "+
			"can also be specified via the MISO_CLIENT_CERT environment variable.")
	fs.Var(&f.keyFile, "client-key",
		"Path to a client key file to use for TLS when 'verify_incoming' is enabled. This "+
			"can also be specified via the MISO_CLIENT_KEY environment variable.")
	fs.Var(&f.tlsServerName, "tls-server-name",
		"The server name to use as the SNI host when connecting via TLS. This "+
			"can also be specified via the MISO_TLS_SERVER_NAME environment variable.")
	return fs
}

// ServerFlags returns the flags of the datacenter and the stale reads.
func (f *HTTPFlags) ServerFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.Var(&f.datacenter, "datacenter",
		"Name of the datacenter to query. If unspecified, this will default to "+
			"the datacenter of the queried agent.")
	fs.Var(&f.stale, "stale",
		"Permit any OpenMiso server (non-leader) to respond to this request. This "+
			"allows for lower latency and higher throughput, but can result in "+
			"stale data. This option has no effect on non-read operations. The "+
			"default value is false.")
	return fs
}

// MultiTenancyFlags returns the flags of the namespace and the partition.
func (f *HTTPFlags) MultiTenancyFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.Var(&f.namespace, "namespace",
		"Specifies the namespace to query. If not provided, the namespace will be inferred "+
			"from the request's ACL token, or will default to the `default` namespace. "+
			"namespaces are not supported yet.")
	f.AddPartitionFlag(fs)
	return fs
}

// PartitionFlag returns a flag set with only the partition flag.
func (f *HTTPFlags) PartitionFlag() *flag.FlagSet {
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	f.AddPartitionFlag(fs)
	return fs
}

// Addr returns the value of the -http-addr flag.
func (f *HTTPFlags) Addr() string {
	return f.address.String()
}

// Datacenter returns the value of the -datacenter flag.
func (f *HTTPFlags) Datacenter() string {
	return f.datacenter.String()
}

// Namespace returns the value of the -namespace flag.
func (f *HTTPFlags) Namespace() string {
	return f.namespace.String()
}

// Partition returns the value of the -partition flag.
func (f *HTTPFlags) Partition() string {
	return f.partition.String()
}

// Stale returns the value of the -stale flag. It is false if the user did
// not set the flag.
func (f *HTTPFlags) Stale() bool {
	if f.stale.v == nil {
		return false
	}
	return *f.stale.v
}

// Token returns the value of the -token flag.
func (f *HTTPFlags) Token() string {
	return f.token.String()
}

// SetToken sets the value of the -token flag.
func (f *HTTPFlags) SetToken(v string) error {
	return f.token.Set(v)
}

// TokenFile returns the value of the -token-file flag.
func (f *HTTPFlags) TokenFile() string {
	return f.tokenFile.String()
}

// SetTokenFile sets the value of the -token-file flag.
func (f *HTTPFlags) SetTokenFile(v string) error {
	return f.tokenFile.Set(v)
}

// ReadTokenFile returns the token in the file of the -token-file flag,
// without the white space at the two ends. It returns an empty token if the
// flag is not set.
func (f *HTTPFlags) ReadTokenFile() (string, error) {
	tokenFile := f.tokenFile.String()
	if tokenFile == "" {
		return "", nil
	}

	data, err := os.ReadFile(tokenFile) //nolint:gosec // G304: the user gives the token file.
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(data)), nil
}

// APIClient returns an API client with the default configuration and the
// values of the flags.
func (f *HTTPFlags) APIClient() (*api.Client, error) {
	c := api.DefaultConfig()

	f.MergeOntoConfig(c)

	return api.NewClient(c)
}

// MergeOntoConfig puts the value of each flag that the user set into c.
func (f *HTTPFlags) MergeOntoConfig(c *api.Config) {
	f.address.Merge(&c.Address)
	f.token.Merge(&c.Token)
	f.tokenFile.Merge(&c.TokenFile)
	f.caFile.Merge(&c.TLSConfig.CAFile)
	f.caPath.Merge(&c.TLSConfig.CAPath)
	f.certFile.Merge(&c.TLSConfig.CertFile)
	f.keyFile.Merge(&c.TLSConfig.KeyFile)
	f.tlsServerName.Merge(&c.TLSConfig.Address)
	f.datacenter.Merge(&c.Datacenter)
	f.namespace.Merge(&c.Namespace)
	f.partition.Merge(&c.Partition)
}

// AddPartitionFlag adds the -partition flag to fs.
func (f *HTTPFlags) AddPartitionFlag(fs *flag.FlagSet) {
	fs.Var(&f.partition, "partition",
		"Specifies the admin partition to query. If not provided, the admin partition will be inferred "+
			"from the request's ACL token, or will default to the `default` admin partition. "+
			"Admin partitions are not supported yet.")
}
