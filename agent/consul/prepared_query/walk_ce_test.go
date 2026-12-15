// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package prepared_query

// entMetaWalkFields holds the fields of the embedded EnterpriseMeta that the
// walk visits. The Namespace field came in ADR-0024.
var entMetaWalkFields = []string{".Namespace:", ".Partition:"}
