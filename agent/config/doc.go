// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package config reads the configuration of the OpenMiso agent.
//
// The user gives the configuration in CUE or JSON files (ADR-0007). The
// agent has only these flags (ADR-0008): -config, -dev, -tag, -log-level,
// -version and the flag that only checks the configuration. No flag sets a
// value of a file, and the agent reads no environment variable for its
// settings.
//
// The builder makes the configuration in three layers:
//
//   - The built-in defaults, the auto-config source and the test defaults.
//   - The user sources: the files, the CUE fragments and the dev
//     configuration. The builder unifies them with CUE. Two sources that give
//     different values to one key are an error. No user source overrides
//     another.
//   - The internal overrides, for example the values that a user cannot set.
//
// A later layer overrides an earlier layer.
//
// The user configuration (Config) has pointer values, so the builder can find
// a value that a source does not set. The runtime configuration
// (RuntimeConfig) has no pointer values. Give it by value, so that no code
// changes it by accident. To change the runtime configuration, make a new
// RuntimeConfig.
package config
