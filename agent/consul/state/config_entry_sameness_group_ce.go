// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"

	"github.com/hashicorp/go-memdb"
	"github.com/infrashift/openmiso/agent/configentry"
	"github.com/infrashift/openmiso/agent/structs"
)

// SamenessGroupDefaultIndex is the index of the default sameness group. It
// gives no keys. TODO(ADR-0013): Phase 7 adds the sameness groups.
type SamenessGroupDefaultIndex struct{}

// FromObject gives no key for an object.
func (*SamenessGroupDefaultIndex) FromObject(_ interface{}) (ok bool, keys [][]byte, err error) {
	return false, nil, nil
}

// FromArgs gives no key for the arguments.
func (*SamenessGroupDefaultIndex) FromArgs(_ ...interface{}) ([]byte, error) {
	return nil, nil
}

// checkSamenessGroup rejects each sameness-group config entry.
// TODO(ADR-0013): Phase 7 adds the sameness groups.
func checkSamenessGroup(_ ReadTxn, _ structs.ConfigEntry) error {
	return fmt.Errorf("sameness-groups are an enterprise-only feature")
}

// getSamenessGroupConfigEntryTxn gives a sameness-group config entry. It
// gives no entry. TODO(ADR-0013): Phase 7 adds the sameness groups.
func getSamenessGroupConfigEntryTxn(
	_ ReadTxn,
	_ memdb.WatchSet,
	_ string,
	_ map[configentry.KindName]structs.ConfigEntry,
	_ string,
) (uint64, *structs.SamenessGroupConfigEntry, error) {
	return 0, nil, nil
}

// getDefaultSamenessGroup gives the default sameness group of a partition. It
// gives no group. TODO(ADR-0013): Phase 7 adds the sameness groups.
func getDefaultSamenessGroup(_ ReadTxn, _ memdb.WatchSet, _ string) (uint64, *structs.SamenessGroupConfigEntry, error) {
	return 0, nil, nil
}
