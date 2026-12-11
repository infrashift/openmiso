// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfgglue

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
)

// recordingRemoteHealth keeps the last request that it gets.
type recordingRemoteHealth struct {
	req *structs.ServiceSpecificRequest
}

func (h *recordingRemoteHealth) Notify(_ context.Context, req *structs.ServiceSpecificRequest, _ string, _ chan<- proxycfg.UpdateEvent) error {
	h.req = req
	return nil
}

// TestServerHealth_RemoteRequestHasNoSourceNode checks the requests that the
// server health sources send for another datacenter. They have no source node,
// so the client source can use the event stream. The request of the caller
// must not change.
func TestServerHealth_RemoteRequestHasNoSourceNode(t *testing.T) {
	t.Parallel()

	deps := ServerDataSourceDeps{Datacenter: "dc1"}
	sources := map[string]func(proxycfg.Health) proxycfg.Health{
		"streaming": func(remote proxycfg.Health) proxycfg.Health { return ServerHealth(deps, remote) },
		"blocking":  func(remote proxycfg.Health) proxycfg.Health { return ServerHealthBlocking(deps, remote) },
	}
	for name, newSource := range sources {
		newSource := newSource
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			remote := &recordingRemoteHealth{}
			req := &structs.ServiceSpecificRequest{
				Datacenter:  "dc2",
				ServiceName: "web",
				Connect:     true,
				Source:      structs.QuerySource{Datacenter: "dc1", Node: "server-1"},
			}
			require.NoError(t, newSource(remote).Notify(context.Background(), req, "id", nil))

			require.NotNil(t, remote.req)
			require.Empty(t, remote.req.Source.Node)
			require.Equal(t, "dc1", remote.req.Source.Datacenter)
			require.Equal(t, "web", remote.req.ServiceName)
			require.Equal(t, "server-1", req.Source.Node, "the request of the caller must not change")
		})
	}
}
