// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package envoy

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/hashicorp/go-sockaddr/template"

	"github.com/infrashift/openmiso/api"
)

const defaultGatewayPort int = 8443

// ServiceAddressValue is a flag.Value. It parses an addr:port string into an
// api.ServiceAddress.
type ServiceAddressValue struct {
	value api.ServiceAddress
}

// String returns the address as addr:port. For an empty value it returns the
// default port with no address.
func (s *ServiceAddressValue) String() string {
	if s == nil || (s.value.Port == 0 && s.value.Address == "") {
		return fmt.Sprintf(":%d", defaultGatewayPort)
	}
	return fmt.Sprintf("%v:%d", s.value.Address, s.value.Port)
}

// Value returns the address. For an empty value it returns the default port
// with no address.
func (s *ServiceAddressValue) Value() api.ServiceAddress {
	if s == nil || s.value.Port == 0 && s.value.Address == "" {
		return api.ServiceAddress{Port: defaultGatewayPort}
	}
	return s.value
}

// Set parses raw and sets the address.
func (s *ServiceAddressValue) Set(raw string) error {
	var err error
	s.value, err = parseAddress(raw)
	return err
}

func parseAddress(raw string) (api.ServiceAddress, error) {
	result := api.ServiceAddress{}
	x, err := template.Parse(raw)
	if err != nil {
		return result, fmt.Errorf("Error parsing address %q: %w", raw, err) //nolint:staticcheck // ST1005: the command writes this text in its error line.
	}

	addr, portStr, err := net.SplitHostPort(x)
	// The error text comes from net/ipsock.go of Go.
	if err != nil {
		if !strings.Contains(err.Error(), "missing port in address") {
			return result, fmt.Errorf("Error parsing address %q: %w", x, err) //nolint:staticcheck // ST1005: the command writes this text in its error line.
		}

		// When there is no port, the full input is the address.
		if ip := net.ParseIP(x); ip == nil {
			return result, fmt.Errorf("Error parsing address %q: not an IP address", x) //nolint:staticcheck // ST1005: the command writes this text in its error line.
		}
		addr = x
	}

	port := defaultGatewayPort
	if portStr != "" {
		port, err = strconv.Atoi(portStr)
		if err != nil {
			return result, fmt.Errorf("Error parsing port %q: %w", portStr, err) //nolint:staticcheck // ST1005: the command writes this text in its error line.
		}
	}

	result.Address = addr
	result.Port = port
	return result, nil
}

// ServiceAddressMapValue is a flag.Value. It parses name=addr:port strings
// into a map of api.ServiceAddress values.
type ServiceAddressMapValue struct {
	value map[string]api.ServiceAddress
}

// String returns the addresses as name=addr:port pairs.
func (s *ServiceAddressMapValue) String() string {
	var buf strings.Builder
	for k, v := range s.value {
		fmt.Fprintf(&buf, "%v=%v:%d,", k, v.Address, v.Port)
	}
	return buf.String()
}

// Set parses raw as name=addr:port and adds the address to the map.
func (s *ServiceAddressMapValue) Set(raw string) error {
	if s.value == nil {
		s.value = make(map[string]api.ServiceAddress)
	}
	idx := strings.Index(raw, "=")
	if idx == -1 {
		return fmt.Errorf(`Missing "=" in argument: %s`, raw) //nolint:staticcheck // ST1005: the command writes this text in its error line.
	}
	key, value := raw[0:idx], raw[idx+1:]
	var err error
	s.value[key], err = parseAddress(value)
	return err
}
