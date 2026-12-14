// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package tls holds the "miso tls" command and the file helpers of its
// subcommands.
package tls

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// File modes of the files that the subcommands write. The umask can only
// remove permission bits from these modes.
const (
	// CertFileMode is the mode of a certificate file. A certificate is
	// public data.
	CertFileMode os.FileMode = 0o644

	// KeyFileMode is the mode of a private key file. Only the owner can
	// read or write the file.
	KeyFileMode os.FileMode = 0o600
)

// New returns the "miso tls" command. It only shows the help of its
// subcommands.
func New() *cmd {
	return &cmd{}
}

// cmd is the "miso tls" command.
type cmd struct{}

// Run shows the help.
func (c *cmd) Run(_ []string) int {
	return cli.RunResultHelp
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return flags.Usage(help, nil)
}

// FileDoesNotExist returns true when no file, directory or symbolic link
// has the name file. It does not follow a symbolic link. So a symbolic
// link that points to no file is a file that exists.
func FileDoesNotExist(file string) bool {
	_, err := os.Lstat(file)
	return errors.Is(err, os.ErrNotExist)
}

// WriteNewFile writes data to a new file at path with the mode perm.
//
// WriteNewFile does not replace a file that exists. It does not follow a
// symbolic link at path. In these two conditions it returns an error and
// does not change the file. When a write fails, WriteNewFile removes the
// new file.
func WriteNewFile(path string, data []byte, perm os.FileMode) error {
	clean := filepath.Clean(path)
	fh, err := os.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = fh.Write(data)
	if err == nil {
		err = fh.Sync()
	}
	closeErr := fh.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(clean) //nolint:errcheck // The write error is more important. semscope: allow(NASA-P10-07) The write error is more important.
		return err
	}
	return nil
}

// WriteNewPair writes a certificate and its private key to two new files.
// It writes the certificate first. When it cannot write the key, it
// removes the certificate file. So it does not keep half of a pair.
func WriteNewPair(certFile string, cert []byte, keyFile string, key []byte) error {
	if err := WriteNewFile(certFile, cert, CertFileMode); err != nil {
		return err
	}
	if err := WriteNewFile(keyFile, key, KeyFileMode); err != nil {
		_ = os.Remove(filepath.Clean(certFile)) //nolint:errcheck // The key error is more important. semscope: allow(NASA-P10-07) The key error is more important.
		return err
	}
	return nil
}

const synopsis = `Builtin helpers for creating CAs and certificates`

const help = `
Usage: miso tls <subcommand> <subcommand> [options]

  This command has subcommands for interacting with OpenMiso TLS.

  Here are some simple examples, and more detailed examples are available
  in the subcommands or the documentation.

  Create a CA

    $ miso tls ca create

  Create a server certificate

    $ miso tls cert create -server

  Create a client certificate

    $ miso tls cert create -client

  For more examples, ask for subcommand help or view the documentation.
`
