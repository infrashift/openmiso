// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"errors"
	"fmt"
)

// MaxPartitionNameLength is the maximum length of a partition name. It is the
// maximum length of a DNS label.
const MaxPartitionNameLength = 63

// ErrPartitionNotFound is the error for a partition that does not exist.
var ErrPartitionNotFound = errors.New("partition not found") // semscope: allow(NASA-P10-06) a sentinel error

// ErrPartitionBeingDeleted is the error for a write into a partition that
// has a delete request.
var ErrPartitionBeingDeleted = errors.New("partition is being deleted") // semscope: allow(NASA-P10-06) a sentinel error

// ErrInvalidPartitionName is the error for a partition name that does not
// obey the name rules of ADR-0025.
var ErrInvalidPartitionName = errors.New("invalid partition name") // semscope: allow(NASA-P10-06) a sentinel error

// ValidatePartitionName gives an error when name is not a valid partition
// name. The rules are the namespace rules: 1 to 63 lowercase letters, digits
// and hyphens. The name starts and ends with a letter or a digit. Call
// NormalizePartition first to make the name lowercase.
func ValidatePartitionName(name string) error {
	if problem := labelProblem(name, MaxPartitionNameLength); problem != "" {
		return fmt.Errorf("%w %q: %s", ErrInvalidPartitionName, name, problem)
	}
	return nil
}

// RequireDefaultPartition gives ErrPartitionNotFound when the partition of m
// is not the default partition. TODO(ADR-0025): step 4 replaces it with a
// check that the partition exists.
func (m *EnterpriseMeta) RequireDefaultPartition() error {
	m.NormalizePartition()
	if p := m.PartitionOrEmpty(); p != "" {
		return fmt.Errorf("%w: %q", ErrPartitionNotFound, p)
	}
	return nil
}
