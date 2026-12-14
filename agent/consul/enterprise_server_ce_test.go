// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"log/slog"
	"testing"
)

func newDefaultDepsEnterprise(t *testing.T, _ *slog.Logger, _ *Config) EnterpriseDeps { //nolint:unparam // the CE build has no enterprise deps; the enterprise build returns its deps.
	t.Helper()
	return EnterpriseDeps{}
}
