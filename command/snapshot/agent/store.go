// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/infrashift/openmiso/snapshot"
)

// unverifiedLife is the time after which an unverified file is garbage of an
// agent that did not stop correctly.
const unverifiedLife = 24 * time.Hour

// localStore keeps the snapshots in a directory. The name of a snapshot is
// miso-<id>.snap. The ID is a UNIX time in nanoseconds, and each new snapshot
// has a larger ID than the stored snapshots. The store does not touch other
// files in the directory.
type localStore struct {
	dir string
}

// openLocalStore checks that dir is a directory. It does not make the directory,
// because a directory that does not exist can be a disk that is not mounted.
func openLocalStore(dir string) (*localStore, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("the snapshot directory is not available: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("the snapshot path %q is not a directory", dir)
	}
	return &localStore{dir: dir}, nil
}

func (s *localStore) path(id int64) string {
	return filepath.Join(s.dir, fmt.Sprintf("miso-%019d.snap", id))
}

// ids gives the IDs of the stored snapshots and of the unverified files. The
// first ID is the oldest.
func (s *localStore) ids() (stored []int64, unverified map[string]int64, err error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, nil, fmt.Errorf("list the snapshots: %w", err)
	}
	name := regexp.MustCompile(`^miso-(\d{19})\.snap(` + regexp.QuoteMeta(snapshot.UnverifiedSuffix) + `.*)?$`)
	unverified = make(map[string]int64)
	for _, entry := range entries {
		match := name.FindStringSubmatch(entry.Name())
		if match == nil || !entry.Type().IsRegular() {
			continue
		}
		id, err := strconv.ParseInt(match[1], 10, 64)
		if err != nil {
			continue // The number is too large for an ID, so the agent did not make the file.
		}
		if match[2] == "" {
			stored = append(stored, id)
		} else {
			unverified[entry.Name()] = id
		}
	}
	slices.Sort(stored)
	return stored, unverified, nil
}

// newest gives the time of the newest snapshot. It is false if there is none.
func (s *localStore) newest() (time.Time, bool, error) {
	stored, _, err := s.ids()
	if err != nil || len(stored) == 0 {
		return time.Time{}, false, err
	}
	return time.Unix(0, stored[len(stored)-1]), true, nil
}

// save verifies the snapshot in and stores it. It returns the ID.
func (s *localStore) save(now time.Time, in io.Reader) (int64, error) {
	stored, _, err := s.ids()
	if err != nil {
		return 0, err
	}
	id := now.UnixNano()
	if len(stored) > 0 {
		// The clock can go back. The new snapshot must still be the newest.
		id = max(id, stored[len(stored)-1]+1)
	}
	return id, snapshot.WriteFile(in, s.path(id))
}

// prune deletes the oldest snapshots and keeps the newest ones. The last argument
// sets how many to keep. With 0, all snapshots stay. It also deletes old unverified files.
func (s *localStore) prune(now time.Time, retain int) (int, error) {
	stored, unverified, err := s.ids()
	if err != nil {
		return 0, err
	}
	var errs []error
	for name, id := range unverified {
		if now.Sub(time.Unix(0, id)) > unverifiedLife {
			errs = append(errs, os.Remove(filepath.Join(s.dir, name)))
		}
	}
	deleted := 0
	if retain > 0 && len(stored) > retain {
		for _, id := range stored[:len(stored)-retain] {
			err := os.Remove(s.path(id))
			errs = append(errs, err)
			if err == nil {
				deleted++
			}
		}
	}
	return deleted, errors.Join(errs...)
}
