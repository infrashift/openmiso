// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxy

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/connect/proxy"
)

// FlagUpstreams implements the flag.Value interface. It lets the user give
// the -upstream flag more than one time. It records the name of each
// upstream and its local port.
//
// The syntax of the value is "name:addr". The addr is "port" or
// "host:port". Examples: "db:8181", "db:127.0.0.10:8282".
//
// Unix domain sockets need an extension of this syntax. The forms "path"
// and "path:mode" are ambiguous. A check for a numeric port can possibly
// find a "path" alone, but this is not reliable.
type FlagUpstreams map[string]proxy.UpstreamConfig

// String returns the upstreams as text.
func (f *FlagUpstreams) String() string {
	return fmt.Sprintf("%v", *f)
}

// Set parses one "name:addr" value and adds the upstream to the map.
func (f *FlagUpstreams) Set(value string) error {
	name, portRaw, ok := strings.Cut(value, ":")
	if !ok {
		//nolint:staticcheck // ST1005: the flag package writes this text as the error line of the command.
		return fmt.Errorf("Upstream value should be name:addr in %q", value)
	}

	addr := ""
	if host, port, found := strings.Cut(portRaw, ":"); found {
		addr = host
		portRaw = port
	}

	destinationType := api.UpstreamDestTypeService
	if base, typ, found := strings.Cut(name, "."); found {
		name = base
		switch typ {
		case "", string(api.UpstreamDestTypeService):
			destinationType = api.UpstreamDestTypeService

		case "query":
			destinationType = api.UpstreamDestTypePreparedQuery

		default:
			//nolint:staticcheck // ST1005: the flag package writes this text as the error line of the command.
			return fmt.Errorf(
				"Upstream type must be blank, 'service', or 'query'. Got: %q", typ)
		}
	}

	port, err := strconv.ParseInt(portRaw, 0, 0)
	if err != nil {
		return err
	}

	if *f == nil {
		*f = make(map[string]proxy.UpstreamConfig)
	}

	(*f)[name] = proxy.UpstreamConfig{
		LocalBindAddress: addr,
		LocalBindPort:    int(port),
		DestinationName:  name,
		DestinationType:  destinationType,
	}

	return nil
}
