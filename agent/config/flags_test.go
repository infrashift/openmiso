// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"flag"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAddFlags_WithParse tests that the flags of the agent set the fields of
// LoadOpts. TestLoad_IntegrationWithFlags tests the runtime configuration.
func TestAddFlags_WithParse(t *testing.T) {
	tests := []struct {
		args     []string
		expected LoadOpts
	}{
		{},
		{
			args:     []string{`-config`, `a`, `-config`, `b`},
			expected: LoadOpts{ConfigFiles: []string{"a", "b"}},
		},
		{
			args:     []string{`-dev`},
			expected: LoadOpts{DevMode: pBool(true)},
		},
		{
			args:     []string{`-dev=false`},
			expected: LoadOpts{DevMode: pBool(false)},
		},
		{
			args:     []string{`-tag`, `dc=east`, `-tag`, `port=1`},
			expected: LoadOpts{Tags: []string{"dc=east", "port=1"}},
		},
		{
			args:     []string{`-log-level`, `TRACE`},
			expected: LoadOpts{LogLevel: "TRACE"},
		},
	}

	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			flags := LoadOpts{}
			fs := flag.NewFlagSet("", flag.ContinueOnError)
			AddFlags(fs, &flags)
			require.NoError(t, fs.Parse(tt.args))
			require.Empty(t, fs.Args())
			require.Equal(t, tt.expected, flags)
		})
	}
}

// TestAddFlags_Removed tests that a removed agent flag is an error
// (ADR-0008).
func TestAddFlags_Removed(t *testing.T) {
	for _, arg := range []string{"-data-dir=/tmp", "-server", "-bind=127.0.0.1", "-config-file=a.cue", "-config-dir=d"} {
		fs := flag.NewFlagSet("", flag.ContinueOnError)
		fs.SetOutput(&strings.Builder{})
		AddFlags(fs, &LoadOpts{})
		require.Error(t, fs.Parse([]string{arg}), arg)
	}
}
