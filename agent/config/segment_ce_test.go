// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"testing"

	"github.com/infrashift/openmiso/sdk/testutil"
)

func TestSegments(t *testing.T) {
	dataDir := testutil.TempDir(t, "consul")

	tests := []testCase{
		{
			desc: "segment name not in CE",
			args: []string{
				`-data-dir=` + dataDir,
			},
			cue: []string{`
				server:  true
				segment: "a"
			`},
			expectedErr: `Network segments are not supported in this version of OpenMiso`,
			expectedWarnings: []string{
				enterpriseConfigKeyError{key: "segment"}.Error(),
			},
		},
		{
			desc: "segment port must be set",
			args: []string{
				`-data-dir=` + dataDir,
			},
			cue: []string{`
				segments: [{
					name: "x"
				}]
			`},
			expectedErr: `Port for segment "x" cannot be <= 0`,
			expectedWarnings: []string{
				enterpriseConfigKeyError{key: "segments"}.Error(),
			},
		},
		{
			desc: "segments not in CE",
			args: []string{
				`-data-dir=` + dataDir,
			},
			cue: []string{`
				segments: [{
					name: "x"
					port: 123
				}]
			`},
			expectedErr: `Network segments are not supported in this version of OpenMiso`,
			expectedWarnings: []string{
				enterpriseConfigKeyError{key: "segments"}.Error(),
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.desc, tc.run(dataDir))
	}
}
