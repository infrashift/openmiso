// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package pipebootstrap

import (
	"strings"
	"testing"

	"github.com/hashicorp/cli"
)

func TestConnectEnvoyPipeBootstrapCommand_noTabs(t *testing.T) {
	if strings.ContainsRune(New(cli.NewMockUi()).Help(), '\t') {
		t.Fatal("help has tabs")
	}
}
