// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"context"
	"fmt"
	"log/slog"

	"google.golang.org/protobuf/proto"

	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
	"github.com/infrashift/openmiso/logging"

	"github.com/infrashift/openmiso/agent/proxycfg"
)

// ResourceGenerator belongs to one gRPC stream and creates xDS
// resources for one client.
type ResourceGenerator struct {
	Logger *slog.Logger

	// logCtx is the context of the trace lines: the context of the stream.
	logCtx context.Context

	CfgFetcher     ConfigFetcher
	IncrementalXDS bool

	ProxyFeatures xdscommon.SupportedProxyFeatures
}

// NewResourceGenerator returns a ResourceGenerator for one stream.
func NewResourceGenerator(
	logCtx context.Context,
	logger *slog.Logger,
	cfgFetcher ConfigFetcher,
	incrementalXDS bool,
) *ResourceGenerator {
	return &ResourceGenerator{
		Logger:         logger,
		logCtx:         logCtx,
		CfgFetcher:     cfgFetcher,
		IncrementalXDS: incrementalXDS,
	}
}

// AllResourcesFromSnapshot returns the resources of each xDS type for the
// snapshot.
func (g *ResourceGenerator) AllResourcesFromSnapshot(cfgSnap *proxycfg.ConfigSnapshot) (map[string][]proto.Message, error) {
	all := make(map[string][]proto.Message)
	for _, typeURL := range []string{xdscommon.ListenerType, xdscommon.RouteType, xdscommon.ClusterType, xdscommon.EndpointType, xdscommon.SecretType} {
		res, err := g.resourcesFromSnapshot(typeURL, cfgSnap)
		if err != nil {
			return nil, fmt.Errorf("failed to generate xDS resources for %q: %w", typeURL, err)
		}
		all[typeURL] = res
	}
	return all, nil
}

func (g *ResourceGenerator) resourcesFromSnapshot(typeURL string, cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	switch typeURL {
	case xdscommon.ListenerType:
		return g.listenersFromSnapshot(cfgSnap)
	case xdscommon.RouteType:
		return g.routesFromSnapshot(cfgSnap)
	case xdscommon.ClusterType:
		return g.clustersFromSnapshot(cfgSnap)
	case xdscommon.EndpointType:
		return g.endpointsFromSnapshot(cfgSnap)
	case xdscommon.SecretType:
		return g.secretsFromSnapshot(cfgSnap)
	default:
		return nil, fmt.Errorf("unknown typeUrl: %s", typeURL)
	}
}

// trace writes a trace line to the logger of the generator.
func (s *ResourceGenerator) trace(msg string, args ...any) {
	logging.Trace(s.logCtx, s.Logger, msg, args...)
}
