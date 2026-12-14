// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

// SamenessGroupConfigEntry is the config entry of a sameness group. A sameness
// group is a set of partitions and peers that have the same services.
type SamenessGroupConfigEntry struct {
	Kind               string
	Name               string
	Partition          string `json:",omitempty"`
	DefaultForFailover bool   `json:",omitempty" alias:"default_for_failover"`
	IncludeLocal       bool   `json:",omitempty" alias:"include_local"`
	Members            []SamenessGroupMember
	Meta               map[string]string `json:",omitempty"`
	CreateIndex        uint64
	ModifyIndex        uint64
}

// SamenessGroupMember is a member of a sameness group: a partition or a peer.
type SamenessGroupMember struct {
	Partition string `json:",omitempty"`
	Peer      string `json:",omitempty"`
}

// GetKind implements ConfigEntry.
func (s *SamenessGroupConfigEntry) GetKind() string { return s.Kind }

// GetName implements ConfigEntry.
func (s *SamenessGroupConfigEntry) GetName() string { return s.Name }

// GetPartition implements ConfigEntry.
func (s *SamenessGroupConfigEntry) GetPartition() string { return s.Partition }

// GetNamespace implements ConfigEntry.
func (s *SamenessGroupConfigEntry) GetNamespace() string { return "" }

// GetCreateIndex implements ConfigEntry.
func (s *SamenessGroupConfigEntry) GetCreateIndex() uint64 { return s.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (s *SamenessGroupConfigEntry) GetModifyIndex() uint64 { return s.ModifyIndex }

// GetMeta implements ConfigEntry.
func (s *SamenessGroupConfigEntry) GetMeta() map[string]string { return s.Meta }
