// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// ipv6SupportProcFile exists only when the kernel supports IPv6.
const ipv6SupportProcFile = "/proc/net/if_inet6"

// kernelSupportsIPv6 tells if the kernel supports IPv6. A stat of a proc file
// is cheap, so the function does not keep the result.
func kernelSupportsIPv6() (bool, error) {
	_, err := os.Stat(ipv6SupportProcFile)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("error checking for ipv6 support file %s: %w", ipv6SupportProcFile, err)
	}

	return true, nil
}
