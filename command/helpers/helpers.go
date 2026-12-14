// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package helpers contains the helpers that read the input of the commands:
// data from a file or stdin, and config entries.
package helpers

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/hashicorp/go-multierror"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/internal/cueconfig"
	"github.com/infrashift/openmiso/lib/decode"
)

// loadFromFile returns the contents of the file path.
func loadFromFile(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the user gives the file.
	if err != nil {
		return "", fmt.Errorf("Failed to read file: %w", err) //nolint:staticcheck // ST1005: the commands write this text as their error line.
	}
	return string(data), nil
}

// loadFromStdin returns all the data of stdin. A test can give testStdin in
// place of stdin.
func loadFromStdin(testStdin io.Reader) (string, error) {
	var stdin io.Reader = os.Stdin
	if testStdin != nil {
		stdin = testStdin
	}

	var b bytes.Buffer
	if _, err := io.Copy(&b, stdin); err != nil {
		return "", fmt.Errorf("Failed to read stdin: %w", err) //nolint:staticcheck // ST1005: the commands write this text as their error line.
	}
	return b.String(), nil
}

// LoadDataSource returns the data of a flag value. "@path" reads the file
// path, and "-" reads stdin. Any other value is the data.
func LoadDataSource(data string, testStdin io.Reader) (string, error) {
	// An empty shell parameter in quotes gives no data.
	if data == "" {
		return "", nil
	}

	switch data[0] {
	case '@':
		return loadFromFile(data[1:])
	case '-':
		if len(data) > 1 {
			return data, nil
		}
		return loadFromStdin(testStdin)
	default:
		return data, nil
	}
}

// LoadDataSourceNoRaw returns the data of a file path, or of stdin for "-".
func LoadDataSourceNoRaw(data string, testStdin io.Reader) (string, error) {
	if data == "" {
		return "", errors.New("Failed to load data: must specify a file path or '-' for stdin") //nolint:staticcheck // ST1005: the commands write this text as their error line.
	}

	if data == "-" {
		return loadFromStdin(testStdin)
	}

	return loadFromFile(data)
}

// ParseConfigEntry decodes a config entry from CUE or JSON data.
func ParseConfigEntry(data string) (api.ConfigEntry, error) {
	raw, err := cueconfig.DecodeMap("config entry", data)
	if err != nil {
		return nil, fmt.Errorf("Failed to decode config entry input: %w", err) //nolint:staticcheck // ST1005: the commands write this text as their error line.
	}

	return newDecodeConfigEntry(raw)
}

// newDecodeConfigEntry decodes a config entry from the map raw. The structs
// package has a similar function: agent/structs/config_entry.go
// DecodeConfigEntry.
func newDecodeConfigEntry(raw map[string]interface{}) (api.ConfigEntry, error) {
	var entry api.ConfigEntry

	kindVal, ok := raw["Kind"]
	if !ok {
		kindVal, ok = raw["kind"]
	}
	if !ok {
		return nil, errors.New("Payload does not contain a kind/Kind key at the top level") //nolint:staticcheck // ST1005: the commands write this text as their error line.
	}

	if kindStr, ok := kindVal.(string); ok {
		newEntry, err := api.MakeConfigEntry(kindStr, "")
		if err != nil {
			return nil, err
		}
		entry = newEntry
	} else {
		return nil, errors.New("Kind value in payload is not a string") //nolint:staticcheck // ST1005: the commands write this text as their error line.
	}

	var md mapstructure.Metadata
	decodeConf := &mapstructure.DecoderConfig{
		DecodeHook: mapstructure.ComposeDecodeHookFunc(
			decode.HookTranslateKeys,
			mapstructure.StringToTimeDurationHookFunc(),
			mapstructure.StringToTimeHookFunc(time.RFC3339),
		),
		Metadata:         &md,
		Result:           &entry,
		WeaklyTypedInput: true,
	}

	decoder, err := mapstructure.NewDecoder(decodeConf)
	if err != nil {
		return nil, err
	}

	err = decoder.Decode(raw)
	if err != nil {
		return nil, err
	}

	for _, k := range md.Unused {
		switch k {
		case "kind", "Kind":
			// The kind field selects the target type. The target does not need
			// the field.
			continue
		}
		err = multierror.Append(err, fmt.Errorf("invalid config key %q", k))
	}
	if err != nil {
		return nil, err
	}

	return entry, nil
}
