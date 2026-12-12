// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package cli

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWriteTable(t *testing.T) {
	tbl := NewTable("IPs", "Virtual", "Cluster Names")
	tbl.AddRow("10.0.0.1", "true", "db.default")
	tbl.AddRow("10.0.0.22, 10.0.0.23", "false", "web.default")

	var buf bytes.Buffer
	require.NoError(t, writeTable(&buf, tbl))

	expect := "" +
		"IPs                   Virtual  Cluster Names\n" +
		"10.0.0.1              true     db.default\n" +
		"10.0.0.22, 10.0.0.23  false    web.default\n"
	require.Equal(t, expect, buf.String())
}
