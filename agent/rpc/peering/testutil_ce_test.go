// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package peering_test

import (
	"log/slog"
	"testing"

	"github.com/infrashift/openmiso/agent/consul"
)

func newDefaultDepsEnterprise(t *testing.T, _ *slog.Logger, _ *consul.Config) consul.EnterpriseDeps { //nolint:unparam // the CE build has no enterprise deps; the enterprise build returns its deps.
	t.Helper()
	return consul.EnterpriseDeps{}
}
