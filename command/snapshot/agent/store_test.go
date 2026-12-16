// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/snapshot"
)

func TestLocalStore_Prune(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := openLocalStore(dir)
	require.NoError(t, err)
	_, found, err := store.newest()
	require.NoError(t, err)
	require.False(t, found)

	now := time.Unix(1_800_000_000, 0)
	for hour := range 5 {
		touch(t, store.path(now.Add(time.Duration(hour)*time.Hour).UnixNano()))
	}
	fresh := store.path(now.UnixNano()) + snapshot.UnverifiedSuffix + ".tmp1"
	old := store.path(now.Add(-48*time.Hour).UnixNano()) + snapshot.UnverifiedSuffix
	keep := []string{
		fresh, filepath.Join(dir, "other.snap"), filepath.Join(dir, "miso-1.snap"),
		filepath.Join(dir, "miso-1800000000000000000.snap.copy"), filepath.Join(dir, "miso-9999999999999999999.snap"),
	}
	for _, path := range append([]string{old}, keep...) {
		touch(t, path)
	}
	require.NoError(t, os.Mkdir(filepath.Join(dir, "miso-1000000000000000000.snap"), 0o700))

	// With 0, each snapshot stays.
	deleted, err := store.prune(now, 0)
	require.NoError(t, err)
	require.Zero(t, deleted)
	require.NoFileExists(t, old)

	deleted, err = store.prune(now, 2)
	require.NoError(t, err)
	require.Equal(t, 3, deleted)
	stored, _, err := store.ids()
	require.NoError(t, err)
	require.Equal(t, []int64{now.Add(3 * time.Hour).UnixNano(), now.Add(4 * time.Hour).UnixNano()}, stored)
	for _, path := range keep {
		require.FileExists(t, path)
	}
	require.DirExists(t, filepath.Join(dir, "miso-1000000000000000000.snap"))
	newest, found, err := store.newest()
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, newest.Equal(now.Add(4*time.Hour)))
}

// TestLocalStore_SaveRefusesBadData checks that bad data gives no file.
func TestLocalStore_SaveRefusesBadData(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := openLocalStore(dir)
	require.NoError(t, err)
	_, err = store.save(time.Now(), strings.NewReader("not a snapshot"))
	require.ErrorContains(t, err, "verifying snapshot file")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestOpenLocalStore_Errors(t *testing.T) {
	t.Parallel()
	_, err := openLocalStore(filepath.Join(t.TempDir(), "missing"))
	require.ErrorIs(t, err, os.ErrNotExist)
	file := filepath.Join(t.TempDir(), "file")
	touch(t, file)
	_, err = openLocalStore(file)
	require.ErrorContains(t, err, "not a directory")
}

func touch(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, nil, 0o600))
}
