// SPDX-License-Identifier: MPL-2.0

package config

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/infrashift/openmiso/agent/audit"
)

// buildAuditSinks gives the sinks of the audit log in the order of their
// names. It gives none when the audit log is off. It refuses a setting that
// it cannot use, so that an agent does not run without its audit log.
func buildAuditSinks(c *Audit) ([]audit.SinkConfig, error) {
	if !boolVal(c.Enabled) {
		return nil, nil
	}
	if len(c.Sinks) == 0 {
		return nil, errors.New("audit: the audit log is enabled, but it has no sink")
	}
	sinks := make([]audit.SinkConfig, 0, len(c.Sinks))
	for name := range c.Sinks {
		raw := c.Sinks[name]
		s, err := buildAuditSink(name, &raw)
		if err != nil {
			return nil, fmt.Errorf("audit.sink[%q]: %w", name, err)
		}
		sinks = append(sinks, s)
	}
	slices.SortFunc(sinks, func(a, b audit.SinkConfig) int { return strings.Compare(a.Name, b.Name) })
	for i := 1; i < len(sinks); i++ {
		for j := range i {
			if sinks[i].Path == sinks[j].Path {
				return nil, fmt.Errorf("audit: the sinks %q and %q have the same path", sinks[j].Name, sinks[i].Name)
			}
		}
	}
	return sinks, nil
}

func buildAuditSink(name string, raw *AuditSink) (audit.SinkConfig, error) {
	s := audit.SinkConfig{
		Name: name, Path: stringVal(raw.Path), Mode: audit.DefaultMode,
		RotateBytes: intVal(raw.RotateBytes), RotateMaxFiles: intVal(raw.RotateMaxFiles),
	}
	for _, option := range []struct {
		key   string
		value *string
		only  string
	}{
		{"type", raw.Type, "file"},
		{"format", raw.Format, "json"},
		{"delivery_guarantee", raw.DeliveryGuarantee, "best-effort"},
	} {
		if got := stringVal(option.value); got != "" && got != option.only {
			return s, fmt.Errorf("%s must be %q, not %q", option.key, option.only, got)
		}
	}
	if raw.Mode != nil {
		mode, err := strconv.ParseUint(*raw.Mode, 8, 32)
		if err != nil || mode == 0 || mode > uint64(os.ModePerm) {
			return s, fmt.Errorf("mode %q must be an octal file mode, for example \"0600\"", *raw.Mode)
		}
		s.Mode = os.FileMode(mode)
	}
	if raw.RotateDuration != nil {
		d, err := time.ParseDuration(*raw.RotateDuration)
		if err != nil {
			return s, fmt.Errorf("rotate_duration: %w", err)
		}
		s.RotateDuration = d
	}
	err := s.Check()
	return s, err
}
