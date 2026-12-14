// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package local

import (
	"github.com/infrashift/openmiso/agent/token"
	testing "github.com/infrashift/openmiso/lib/testinf"
	"github.com/infrashift/openmiso/logging"
)

// TestState returns a configured *State for testing.
func TestState(_ testing.T) *State {
	logger := logging.NewStderr()

	result := NewState(&Config{}, logger, &token.Store{})
	result.TriggerSyncChanges = func() {}
	return result
}
