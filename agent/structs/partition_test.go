// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
)

func TestPartition_Verify(t *testing.T) {
	t.Parallel()
	p := Partition{Name: "Team-A"}
	p.Normalize()
	require.Equal(t, "team-a", p.Name)
	require.NoError(t, p.Verify())
	require.ErrorIs(t, (&Partition{Name: "a_b"}).Verify(), acl.ErrInvalidPartitionName)
	require.ErrorIs(t, (&Partition{}).Verify(), acl.ErrInvalidPartitionName)

	def := DefaultPartition()
	require.Equal(t, acl.DefaultPartitionName, def.Name)
	require.Equal(t, DefaultPartitionDescription, def.Description)
	require.NoError(t, def.Verify())
}

func TestPartition_Clone(t *testing.T) {
	t.Parallel()
	require.Nil(t, (*Partition)(nil).Clone())
	at := time.Unix(100, 0)
	p := &Partition{Name: "a", DisableGossip: true, DeletedAt: &at}
	c := p.Clone()
	require.Equal(t, p, c)
	require.True(t, c.IsDeleted())
	require.NotSame(t, p.DeletedAt, c.DeletedAt)
	require.False(t, (&Partition{}).IsDeleted())
}

func TestEnterpriseMetaHelpers_Partition(t *testing.T) {
	t.Parallel()
	require.Equal(t, "p", DefaultEnterpriseMetaInPartition("P").Partition)
	require.Empty(t, DefaultEnterpriseMetaInPartition("default").Partition)
	w := WildcardEnterpriseMetaInPartition("p")
	require.Equal(t, "p", w.Partition)
	require.Equal(t, acl.WildcardName, w.Namespace)
	require.Empty(t, WildcardEnterpriseMetaInDefaultPartition().Partition)
	require.Empty(t, ReplicationEnterpriseMeta().Partition, "the replication copies only the default partition")
	require.Equal(t, "p", NodeEnterpriseMetaInPartition("p").Partition)

	n := Node{}
	n.OverridePartition("P")
	require.Equal(t, "p", n.Partition)
	ctx := acl.AuthorizerContext{}
	n.FillAuthzContext(&ctx)
	require.Equal(t, "p", ctx.Partition)
}
