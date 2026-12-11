// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package envoy

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestBootstrapConfig_EscapeHatchKeysNeedMeshWrite checks that each raw JSON field of
// BootstrapConfig is an escape hatch key. A service that sets one needs mesh:write.
func TestBootstrapConfig_EscapeHatchKeysNeedMeshWrite(t *testing.T) {
	t.Parallel()

	typ := reflect.TypeOf(BootstrapConfig{})
	found := 0
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		tag := strings.Split(field.Tag.Get("mapstructure"), ",")[0]
		if !strings.Contains(strings.ToLower(tag), "json") {
			continue
		}
		found++
		require.True(t, structs.IsEnvoyEscapeHatchKey(tag), tag)
		require.True(t, structs.IsEnvoyEscapeHatchKey(field.Name), field.Name)
	}
	require.NotZero(t, found)
}
