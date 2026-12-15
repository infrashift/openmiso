// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
)

// validateSourceIntentionEnterpriseMeta refuses an invalid partition name of
// a source (ADR-0025).
func validateSourceIntentionEnterpriseMeta(source, _ *acl.EnterpriseMeta) error {
	if err := ValidateIntentionPartition(source.PartitionOrDefault()); err != nil {
		return fmt.Errorf("Partition: %w", err)
	}
	return nil
}

// normalizeSourceMeta gives the source the partition and the namespace of
// the entry where it has none. Then it gives each value its normal form.
func normalizeSourceMeta(source, entry *acl.EnterpriseMeta) {
	source.MergeNoWildcard(entry)
	source.Normalize()
	keepDefaultNames(source, entry)
}

// keepDefaultNames gives the source the name "default" where its value is
// empty and the value of the entry is not.
//
// The normal form of "default" is the empty value, and an empty value gets
// the value of the entry. The server normalizes an entry again at each write
// of an intention, and a user can write an entry that the API gave. Without
// the name, the source moves to the partition or the namespace of the entry
// (ADR-0024, ADR-0025).
func keepDefaultNames(source, entry *acl.EnterpriseMeta) {
	if source.Partition == "" && entry.PartitionOrEmpty() != "" {
		source.Partition = acl.DefaultPartitionName
	}
	if ns := entry.NamespaceOrEmpty(); source.Namespace == "" && ns != "" && ns != WildcardSpecifier {
		source.Namespace = acl.DefaultNamespaceName
	}
}

func (s *SourceIntention) validateSamenessGroup() error {
	if s.SamenessGroup != "" {
		return fmt.Errorf("sameness groups are not supported yet")
	}

	return nil
}
