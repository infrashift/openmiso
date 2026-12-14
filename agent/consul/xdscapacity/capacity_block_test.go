// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xdscapacity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
)

// failingStore fails each count of the proxies.
type failingStore struct{}

func (failingStore) AbandonCh() <-chan struct{} { return nil }

func (failingStore) ServiceUsage(memdb.WatchSet) (uint64, structs.ServiceUsage, error) {
	return 0, structs.ServiceUsage{}, errors.New("usage failed")
}

// TestController_SetServerCountDoesNotWait checks that SetServerCount returns
// while Run waits to count the proxies again after an error. Before, it
// waited, and the autopilot callback that calls it waited too.
func TestController_SetServerCountDoesNotWait(t *testing.T) {
	t.Parallel()

	adj := NewController(Config{
		Logger:         logging.ToSlog(testutil.Logger(t)),
		GetStore:       func() Store { return failingStore{} },
		SessionLimiter: newTestLimiter(),
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go adj.Run(ctx)

	done := make(chan struct{})
	go func() {
		adj.SetServerCount(3)
		adj.SetServerCount(2)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SetServerCount waited for Run")
	}
}
