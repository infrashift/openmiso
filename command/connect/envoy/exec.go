// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package envoy

import (
	"errors"
	"os/exec"
	"regexp"
)

const (
	envoyVersionFlag = "--version"
)

// execCommand makes the command that gets the Envoy version. The tests
// replace it with a fake.
var execCommand = exec.Command //nolint:gochecknoglobals // the tests replace the exec function with a fake. semscope: allow(NASA-P10-06) the tests replace the exec function with a fake.

func execEnvoyVersion(binary string) (string, error) {
	cmd := execCommand(binary, envoyVersionFlag)

	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	version, err := parseEnvoyVersionNumber(string(output))
	if err != nil {
		return "", err
	}
	return version, nil
}

func parseEnvoyVersionNumber(fullVersion string) (string, error) {
	// Find the major.minor.patch version string in fullVersion with a regular
	// expression. An example input:
	// `envoy  version: 69958e4fe32da561376d8b1d367b5e6942dfba24/1.24.1/Distribution/RELEASE/BoringSSL`
	re := regexp.MustCompile(`(\d+\.\d+\.\d+)`)
	matches := re.FindStringSubmatch(fullVersion)

	// Return an error when there is no match.
	if len(matches) == 0 {
		return "", errors.New("unable to parse Envoy version from output")
	}

	// Return the first match, which is the major.minor.patch version string.
	return matches[0], nil
}
