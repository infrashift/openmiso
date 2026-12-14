// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
)

// stoppableCAProvider fails after Configure, and counts the calls of Stop.
type stoppableCAProvider struct {
	mockCAProvider
	stops int
}

func (p *stoppableCAProvider) State() (map[string]string, error) {
	return nil, errors.New("state failed")
}

func (p *stoppableCAProvider) Stop() { p.stops++ }

// TestCAManager_Initialize_StopsProviderOnError checks that a failed
// Initialize stops the provider it made. Before, the provider stayed, and the
// next try replaced it without a stop, so its goroutines leaked.
func TestCAManager_Initialize_StopsProviderOnError(t *testing.T) {
	conf := DefaultConfig()
	conf.ConnectEnabled = true
	conf.PrimaryDatacenter = "dc1"
	conf.Datacenter = "dc1"
	delegate := NewMockCAServerDelegate(t, conf)
	manager := NewCAManager(delegate, nil, logging.ToSlog(testutil.Logger(t)), conf)

	provider := &stoppableCAProvider{}
	manager.providerShim = provider

	require.Error(t, manager.Initialize())
	require.Equal(t, 1, provider.stops)
	require.Equal(t, caStateUninitialized, manager.state)
}
