// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/go-viper/mapstructure/v2"

	"github.com/infrashift/openmiso/internal/cueconfig"
)

// minInterval is the shortest time between two snapshots. Each snapshot is
// work for the leader of the servers.
const minInterval = time.Minute

// settings is the configuration of the snapshot agent.
type settings struct {
	Log                logSettings      `mapstructure:"log"`
	Snapshot           snapshotSettings `mapstructure:"snapshot"`
	BackupDestinations destinations     `mapstructure:"backup_destinations"`
}

type logSettings struct {
	EnableSyslog   bool   `mapstructure:"enable_syslog"`
	SyslogFacility string `mapstructure:"syslog_facility"`
}

type snapshotSettings struct {
	// Interval is the time between two snapshots. With 0, the agent takes
	// one snapshot and stops.
	Interval time.Duration `mapstructure:"interval"`

	// The agent keeps this number of snapshots. With 0, it keeps all.
	Retain int `mapstructure:"retain"`

	// Service is the name of the agent in the catalog.
	Service string `mapstructure:"service"`

	// DeregisterAfter is the time after which the catalog drops an agent that
	// does not operate. With 0, the service stays.
	DeregisterAfter time.Duration `mapstructure:"deregister_after"`

	// LockKey is the KV key of the lock. Only its holder takes snapshots.
	LockKey string `mapstructure:"lock_key"`

	// MaxFailures is the number of consecutive failures after which the agent
	// releases the lock.
	MaxFailures int `mapstructure:"max_failures"`
}

type destinations struct {
	LocalStorage []localStorage `mapstructure:"local_storage"`
}

type localStorage struct {
	Path string `mapstructure:"path"`
}

func defaultSettings() settings {
	return settings{
		Log: logSettings{SyslogFacility: "LOCAL0"},
		Snapshot: snapshotSettings{
			Interval:        time.Hour,
			Retain:          30,
			Service:         "miso-snapshot",
			DeregisterAfter: 72 * time.Hour,
			LockKey:         "miso-snapshot/lock",
			MaxFailures:     3,
		},
	}
}

// loadSettings unifies the files and the directories in paths (ADR-0007). Two
// files with different values for a key are an error.
func loadSettings(paths []string) (settings, error) {
	var texts []cueconfig.Text
	for _, path := range paths {
		files, err := configFiles(path)
		if err != nil {
			return settings{}, err
		}
		for _, file := range files {
			data, err := os.ReadFile(file) //nolint:gosec // G304: the operator gives the path of the configuration.
			if err != nil {
				return settings{}, fmt.Errorf("read the configuration: %w", err)
			}
			texts = append(texts, cueconfig.Text{Name: file, Data: string(data)})
		}
	}
	if len(texts) == 0 {
		return settings{}, errors.New("no configuration: give a .cue or .json file with -config")
	}
	raw, err := cueconfig.UnifyMap("snapshot agent", texts, nil)
	if err != nil {
		return settings{}, fmt.Errorf("the configuration is not correct: %w", err)
	}
	return decodeSettings(raw)
}

// configFiles gives path, or the .cue and .json files in the directory path in
// alphabetical order.
func configFiles(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("read the configuration: %w", err)
	}
	if !info.IsDir() {
		return []string{path}, nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, fmt.Errorf("read the configuration: %w", err)
	}
	var files []string
	for _, entry := range entries {
		ext := filepath.Ext(entry.Name())
		if !entry.IsDir() && (ext == ".cue" || ext == ".json") {
			files = append(files, filepath.Join(path, entry.Name()))
		}
	}
	slices.Sort(files)
	return files, nil
}

// decodeSettings puts raw on the defaults. An unknown key is an error.
func decodeSettings(raw map[string]interface{}) (settings, error) {
	file := struct {
		Agent settings `mapstructure:"snapshot_agent"`
	}{Agent: defaultSettings()}
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		DecodeHook:  mapstructure.StringToTimeDurationHookFunc(),
		ErrorUnused: true,
		Result:      &file,
	})
	if err != nil {
		return settings{}, err
	}
	if err := decoder.Decode(raw); err != nil {
		return settings{}, fmt.Errorf("the configuration is not correct: %w", err)
	}
	return file.Agent, file.Agent.check()
}

// check gives an error for each value that the agent cannot use.
func (s *settings) check() error {
	var errs []error
	refuse := func(when bool, text string) {
		if when {
			errs = append(errs, errors.New("snapshot_agent."+text))
		}
	}
	refuse(s.Snapshot.Interval != 0 && s.Snapshot.Interval < minInterval,
		fmt.Sprintf("snapshot.interval: use 0 or a minimum of %s", minInterval))
	refuse(s.Snapshot.Retain < 0, "snapshot.retain: use 0 or more")
	refuse(s.Snapshot.Service == "", "snapshot.service: the name is empty")
	refuse(s.Snapshot.DeregisterAfter < 0, "snapshot.deregister_after: use 0 or more")
	refuse(s.Snapshot.LockKey == "", "snapshot.lock_key: the key is empty")
	refuse(s.Snapshot.MaxFailures < 1, "snapshot.max_failures: use 1 or more")
	local := s.BackupDestinations.LocalStorage
	refuse(len(local) != 1 || local[0].Path == "",
		"backup_destinations.local_storage: give one item with a path")
	return errors.Join(errs...)
}
