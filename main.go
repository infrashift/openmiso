// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package main is the miso binary. It runs the subcommands of the command
// package.
package main

import (
	"fmt"
	"io"
	"log"
	"os"

	mcli "github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/command"
	"github.com/infrashift/openmiso/command/cli"
	"github.com/infrashift/openmiso/command/version"
)

func main() {
	os.Exit(realMain())
}

func realMain() int {
	log.SetOutput(io.Discard)

	ui := &cli.BasicUI{
		BasicUi: mcli.BasicUi{Writer: os.Stdout, ErrorWriter: os.Stderr},
	}
	cmds := command.RegisteredCommands(ui)
	names := make([]string, 0, len(cmds))
	for c := range cmds {
		names = append(names, c)
	}

	app := &mcli.CLI{
		Args:         os.Args[1:],
		Commands:     cmds,
		Autocomplete: true,
		Name:         "miso",
		HelpFunc:     mcli.FilteredHelpFunc(names, mcli.BasicHelpFunc("miso")),
		HelpWriter:   os.Stdout,
		ErrorWriter:  os.Stderr,
	}

	if app.IsVersion() {
		cmd := version.New(ui)
		return cmd.Run(nil)
	}

	exitCode, err := app.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error executing CLI: %v\n", err)
		return 1
	}

	return exitCode
}
