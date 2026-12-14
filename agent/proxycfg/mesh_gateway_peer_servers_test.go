// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

// TestPeerHostnamesAndIPs_BadAddressAndInput verifies two things. First, an
// address that does not parse gets no entry. Before, the log said that the
// code skips the address, but an empty hostname with port 0 went to Envoy.
// Second, the function does not sort the slice of the caller. That slice is a
// field of the peering, which other readers share.
func TestPeerHostnamesAndIPs_BadAddressAndInput(t *testing.T) {
	addresses := []string{"10.0.0.2:8503", "no-port", "10.0.0.1:8503", "10.0.0.3:bad"}
	input := append([]string(nil), addresses...)

	hostnames, ips := peerHostnamesAndIPs(logging.NewDiscard(), "peer1", addresses)

	require.Empty(t, hostnames)
	require.Equal(t, []structs.ServiceAddress{
		{Address: "10.0.0.1", Port: 8503},
		{Address: "10.0.0.2", Port: 8503},
	}, ips)
	require.Equal(t, input, addresses, "the caller's slice must not change")
}

// TestPeerHostnamesAndIPs_Hostnames verifies that a hostname address goes
// to the hostname list, in sorted order.
func TestPeerHostnamesAndIPs_Hostnames(t *testing.T) {
	hostnames, ips := peerHostnamesAndIPs(logging.NewDiscard(), "peer1",
		[]string{"b.example.com:8503", "a.example.com:8503"})

	require.Empty(t, ips)
	require.Equal(t, []structs.ServiceAddress{
		{Address: "a.example.com", Port: 8503},
		{Address: "b.example.com", Port: 8503},
	}, hostnames)
}
