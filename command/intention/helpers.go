// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package intention

import (
	"errors"
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/api"
)

// ParseIntentionTarget parses a target of the form
// `<partition>/<namespace>/<name>` and returns the parts. The partition and
// the namespace are optional. If a part is not in the input, the function
// returns an empty string for that part. If the input has two parts, the
// function uses them as `<namespace>/<name>`, not as `<partition>/<name>`.
func ParseIntentionTarget(input string) (name, ns, partition string, err error) {
	ss := strings.Split(input, "/")
	switch len(ss) {
	case 1: // name only
		return ss[0], "", "", nil
	case 2: // namespace/name
		return ss[1], ss[0], "", nil
	case 3: // partition/namespace/name
		return ss[2], ss[1], ss[0], nil
	default:
		return "", "", "", errors.New("input can contain at most two '/'")
	}
}

// GetFromArgs reads the intention that the arguments identify. One argument
// is the ID of the intention. Two arguments are the source and the
// destination of the intention. The "miso intention get" command shows the
// text of the returned error as its error line.
func GetFromArgs(client *api.Client, args []string) (*api.Intention, error) {
	if len(args) == 1 {
		return getByID(client, args[0])
	}
	if len(args) == 2 {
		return getExact(client, args[0], args[1])
	}
	return nil, errors.New("command requires exactly 1 or 2 arguments")
}

// getByID reads the intention with the ID.
func getByID(client *api.Client, id string) (*api.Intention, error) {
	//nolint:staticcheck // SA1019: the CLI keeps the ID form of the old API.
	ixn, _, err := client.Connect().IntentionGet(id, nil)
	if err != nil {
		return nil, fmt.Errorf("Error reading the intention: %w", err) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	if ixn == nil {
		return nil, fmt.Errorf("Intention not found with ID %q", id) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	return ixn, nil
}

// getExact reads the intention with the source and the destination.
func getExact(client *api.Client, source, destination string) (*api.Intention, error) {
	ixn, _, err := client.Connect().IntentionGetExact(source, destination, nil)
	if err != nil {
		return nil, fmt.Errorf("Error reading the intention: %w", err) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	if ixn == nil {
		return nil, fmt.Errorf("Intention not found with source %q and destination %q", source, destination) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	return ixn, nil
}
