// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"fmt"
	"math"
	"strconv"

	"github.com/infrashift/openmiso/lib/assert"
)

// parsePort reads a TCP or UDP port number from text. The callers put the
// port in a uint32 Envoy field, so a value out of range must be an error and
// must not wrap. Before, "-1" gave 4294967295, and "70000" is not a port.
func parsePort(s string) (int, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("invalid port %q: %w", s, err)
	}
	assert.That(n <= math.MaxUint16, "ParseUint with bit size 16 gives at most 65535")
	if n == 0 {
		return 0, fmt.Errorf("invalid port %q: the port must be 1 to 65535", s)
	}
	port := int(n)
	assert.That(port >= 1 && port <= math.MaxUint16, "a port is 1 to 65535")
	return port, nil
}
