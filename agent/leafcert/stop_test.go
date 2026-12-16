// SPDX-License-Identifier: MPL-2.0

package leafcert

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestManager_StopEndsRefresh checks that Stop ends a refresh that waits for a
// change of the CA roots. The refresh must not continue for MaxQueryTime.
func TestManager_StopEndsRefresh(t *testing.T) {
	t.Parallel()
	m, signer := testManager(t, nil)
	signer.UpdateCA(t, nil)

	req := &ConnectCALeafRequest{Datacenter: "dc1", Service: "web", MaxQueryTime: time.Minute}
	first := <-testAsyncGet(t, m, req)
	require.NoError(t, first.Err)

	cert, state := m.getCertData(req.Key()).GetValueAndState()
	req.MinQueryIndex = first.Index
	done := make(chan error, 1)
	go func() {
		newCert, _, err := m.attemptLeafRefresh(req, cert, state)
		if newCert != nil {
			t.Error("the refresh made a certificate after the stop")
		}
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("the refresh did not wait: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	m.Stop()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the refresh continued after the stop")
	}
}
