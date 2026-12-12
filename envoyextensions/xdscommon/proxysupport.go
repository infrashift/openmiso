// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xdscommon

import "strings"

// EnvoyVersions returns the supported Envoy versions, newest first. The list
// has the latest patch release of each supported minor version. Each call
// returns a new slice, so a caller cannot change the list.
func EnvoyVersions() []string {
	return []string{
		"1.40.2",
		"1.39.6",
		"1.38.9",
		"1.37.11",
	}
}

// UnsupportedEnvoyVersions lists any unsupported Envoy versions (mainly minor versions) that fall
// within the range of EnvoyVersions above.
// For example, if patch 1.21.3 (patch 3) had a breaking change, and was not supported
// even though 1.21 is a supported major release, you would then add 1.21.3 to this list.
// This list will be empty in most cases.
//
// see: https://www.consul.io/docs/connect/proxies/envoy#supported-versions
var UnsupportedEnvoyVersions = []string{}

// GetMaxEnvoyMinorVersion grabs the first value in EnvoyVersions and strips the patch number off in order
// to return the maximum supported Envoy minor version
// For example, if the input string is "1.14.1", the function would return "1.14".
func GetMaxEnvoyMinorVersion() string {
	s := strings.Split(EnvoyVersions()[0], ".")
	return s[0] + "." + s[1]
}

// GetMinEnvoyMinorVersion grabs the last value in EnvoyVersions and strips the patch number off in order
// to return the minimum supported Envoy minor version
// For example, if the input string is "1.12.1", the function would return "1.12".
func GetMinEnvoyMinorVersion() string {
	versions := EnvoyVersions()
	s := strings.Split(versions[len(versions)-1], ".")
	return s[0] + "." + s[1]
}
