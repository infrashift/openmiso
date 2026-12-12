// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"flag"
)

// AddFlags adds the flags of the agent to the FlagSet. The flags set fields
// of LoadOpts. The agent gets all other settings from its configuration files
// (ADR-0008).
func AddFlags(fs *flag.FlagSet, f *LoadOpts) {
	fs.Var(newStringSliceValue(&f.ConfigFiles), "config",
		"Path to a configuration file (.cue or .json) or to a directory of such files. "+
			"The agent unifies all files. Can be specified multiple times.")
	fs.Var(newBoolPtrValue(&f.DevMode), "dev",
		"Starts the agent in development mode. The dev values are CUE defaults, so a file can change them.")
	fs.Var(newStringSliceValue(&f.Tags), "tag",
		"Sets a CUE @tag of the configuration files, in the form key=value. "+
			"A tag that no file declares is an error. Can be specified multiple times.")
	fs.StringVar(&f.LogLevel, "log-level", "",
		"Log level of the agent: TRACE, DEBUG, INFO, WARN or ERROR. The default is INFO, or DEBUG with -dev.")
}
