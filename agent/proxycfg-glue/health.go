// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfgglue

import (
	"context"

	"github.com/infrashift/openmiso/agent/cache"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/rpcclient/health"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/agent/submatview"
)

// ClientHealth implements the proxycfg.Health interface. It reads the data
// from the health.Client.
func ClientHealth(client *health.Client) proxycfg.Health {
	return &clientHealth{client}
}

type clientHealth struct {
	client *health.Client
}

func (h *clientHealth) Notify(
	ctx context.Context,
	req *structs.ServiceSpecificRequest,
	correlationID string,
	ch chan<- proxycfg.UpdateEvent,
) error {
	return h.client.Notify(ctx, *req, correlationID, dispatchCacheUpdate(ch))
}

// remoteHealthRequest returns a copy of a health request for another
// datacenter, without the source node. The source node only sorts the result
// by distance, and a server cannot sort by the distance from a node in another
// datacenter. The client health source does not use the event stream when the
// request has a source node. Before, the health watches of dataplane proxies
// for another datacenter did not use the event stream.
func remoteHealthRequest(req *structs.ServiceSpecificRequest) *structs.ServiceSpecificRequest {
	out := *req
	out.Source.Node = ""
	return &out
}

// ServerHealth implements the proxycfg.Health interface. It reads the data
// from a local materialized view. The EventPublisher fills the view.
//
// For a service in a remote datacenter, it uses remoteSource (for example
// ClientHealth).
func ServerHealth(deps ServerDataSourceDeps, remoteSource proxycfg.Health) proxycfg.Health {
	return &serverHealth{deps, remoteSource}
}

type serverHealth struct {
	deps         ServerDataSourceDeps
	remoteSource proxycfg.Health
}

func (h *serverHealth) Notify(ctx context.Context, req *structs.ServiceSpecificRequest, correlationID string, ch chan<- proxycfg.UpdateEvent) error {
	if req.Datacenter != h.deps.Datacenter {
		return h.remoteSource.Notify(ctx, remoteHealthRequest(req), correlationID, ch)
	}

	return h.deps.ViewStore.NotifyCallback(
		ctx,
		&healthRequest{h.deps, *req},
		correlationID,
		dispatchCacheUpdate(ch),
	)
}

type healthRequest struct {
	deps ServerDataSourceDeps
	req  structs.ServiceSpecificRequest
}

func (r *healthRequest) CacheInfo() cache.RequestInfo { return r.req.CacheInfo() }

func (r *healthRequest) NewMaterializer() (submatview.Materializer, error) {
	view, err := health.NewHealthView(r.req)
	if err != nil {
		return nil, err
	}
	return submatview.NewLocalMaterializer(submatview.LocalMaterializerDeps{
		Backend:     r.deps.EventPublisher,
		ACLResolver: r.deps.ACLResolver,
		Deps: submatview.Deps{
			View:    view,
			Logger:  r.deps.slogLogger(),
			Request: health.NewMaterializerRequest(r.req),
		},
	}), nil
}

func (r *healthRequest) Type() string { return "proxycfgglue.Health" }
