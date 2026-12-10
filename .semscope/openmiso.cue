// SPDX-License-Identifier: MPL-2.0

// OpenMiso overlay on the semscope nasa-p10 ruleset. The OKF wiki concept
// "NASA Power of 10 rule map for Go" records the reason for each change.
package overlay

exclude: {
	// Generators write these files. A change to a generator is checked instead.
	"*.pb.go":        "protobuf output"
	"*.pb.binary.go": "protobuf binary marshal output"
	"*.gen.go":       "code generator output"
	"*.deepcopy.go":  "deep-copy output"
	"mock_*.go":      "mockery output"
	// Test data holds inputs for tests, not product code.
	"testdata":       "test inputs"
	"test-fixtures":  "test inputs"
	"test-resources": "test inputs"
}
