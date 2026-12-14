// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hoststats

import (
	"context"
	"testing"

	"github.com/hashicorp/go-metrics"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/logging"
)

// TestNewCollector_AppliesOptions checks that NewCollector gives its options to
// the collector. Before, NewCollector did not use its options.
func TestNewCollector_AppliesOptions(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	labels := []metrics.Label{{Name: "node", Value: "test"}}
	c := NewCollector(ctx, logging.NewDiscard(), t.TempDir(), WithBaseLabels(labels))
	require.Equal(t, labels, c.baseLabels)
}
