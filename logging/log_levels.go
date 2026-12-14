// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"slices"
	"strings"

	"github.com/hashicorp/go-hclog"
)

// allowedLogLevels returns the names of the log levels that the agent
// accepts. ERR is the old name of ERROR.
func allowedLogLevels() []string {
	return []string{"TRACE", "DEBUG", "INFO", "WARN", "ERR", "ERROR"}
}

// ValidateLogLevel reports whether level is the name of a log level. Case
// is not important.
func ValidateLogLevel(level string) bool {
	return slices.Contains(allowedLogLevels(), strings.ToUpper(level))
}

// LevelFromString returns the hclog level of a level name. It accepts the
// old name ERR for ERROR.
func LevelFromString(level string) hclog.Level {
	if strings.EqualFold(level, "ERR") {
		level = "ERROR"
	}
	return hclog.LevelFromString(level)
}
