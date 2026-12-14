// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package submatview

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/proto/private/pbservice"
)

// newErrorMaterializer returns a materializer with a view at index 5 and a
// stored ACL error.
func newErrorMaterializer() *materializer {
	view := &fakeView{srvs: map[string]*pbservice.CheckServiceNode{}}
	m := newMaterializer(logging.NewDiscard(), view, nil)
	m.lock.Lock()
	m.index = 5
	m.notifyUpdateLocked(acl.ErrPermissionDenied)
	m.lock.Unlock()
	return m
}

// TestMaterializer_QueryReturnsStoredError checks that a query that starts
// after an ACL error gets the error, and not the cached value without it.
func TestMaterializer_QueryReturnsStoredError(t *testing.T) {
	t.Parallel()

	t.Run("cached value", func(t *testing.T) {
		m := newErrorMaterializer()
		_, err := m.query(context.Background(), 0)
		require.ErrorIs(t, err, acl.ErrPermissionDenied)
	})

	t.Run("timeout", func(t *testing.T) {
		m := newErrorMaterializer()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		_, err := m.query(ctx, 5)
		require.ErrorIs(t, err, acl.ErrPermissionDenied)
	})

	t.Run("a temporary error waits for the update", func(t *testing.T) {
		m := newErrorMaterializer()
		m.lock.Lock()
		m.err = errors.New("connection reset")
		m.lock.Unlock()
		go func() {
			time.Sleep(10 * time.Millisecond)
			assert.NoError(t, m.updateView(nil, 6))
		}()
		res, err := m.query(context.Background(), 5)
		require.NoError(t, err)
		require.Equal(t, uint64(6), res.Index)
	})

	t.Run("an update removes the error", func(t *testing.T) {
		m := newErrorMaterializer()
		require.NoError(t, m.updateView(nil, 6))
		res, err := m.query(context.Background(), 5)
		require.NoError(t, err)
		require.Equal(t, uint64(6), res.Index)
	})
}
