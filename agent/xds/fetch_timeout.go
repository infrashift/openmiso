// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"fmt"
	"time"

	envoy_cluster_v3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	"github.com/go-viper/mapstructure/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/infrashift/openmiso/lib/assert"
)

// maxXDSFetchTimeout is the largest value of xds_fetch_timeout_ms.
const maxXDSFetchTimeout = 10 * time.Minute

// parseXDSFetchTimeout reads xds_fetch_timeout_ms from the opaque config of a
// proxy. It returns nil when the config does not set it.
//
// Envoy waits 15 seconds for the first EDS response of a cluster. A proxy with
// many upstreams can need more time. When the time ends, Envoy starts the
// cluster with no endpoints.
func parseXDSFetchTimeout(config map[string]interface{}) (*durationpb.Duration, error) {
	var cfg struct {
		XDSFetchTimeoutMs *int `mapstructure:"xds_fetch_timeout_ms"`
	}
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result:           &cfg,
		WeaklyTypedInput: true,
	})
	if err != nil {
		return nil, err
	}
	if err := decoder.Decode(config); err != nil {
		return nil, err
	}
	if cfg.XDSFetchTimeoutMs == nil {
		return nil, nil
	}
	d := time.Duration(*cfg.XDSFetchTimeoutMs) * time.Millisecond
	if d < 0 || d > maxXDSFetchTimeout {
		return nil, fmt.Errorf("xds_fetch_timeout_ms must be 0 to %d", maxXDSFetchTimeout.Milliseconds())
	}
	timeout := durationpb.New(d)
	assert.That(timeout.IsValid(), "a duration in the range is a valid protobuf duration")
	assert.That(timeout.AsDuration() == d, "the protobuf duration keeps the value")
	return timeout, nil
}

// applyXDSFetchTimeout sets the initial fetch timeout of each EDS cluster.
func applyXDSFetchTimeout(clusters []proto.Message, timeout *durationpb.Duration) {
	if timeout == nil {
		return
	}
	assert.That(timeout.IsValid(), "the timeout must be a valid duration")
	for _, m := range clusters {
		c, ok := m.(*envoy_cluster_v3.Cluster)
		if !ok || c.GetEdsClusterConfig().GetEdsConfig() == nil {
			continue
		}
		c.EdsClusterConfig.EdsConfig.InitialFetchTimeout = durationpb.New(timeout.AsDuration())
		assert.That(c.EdsClusterConfig.EdsConfig.InitialFetchTimeout.AsDuration() == timeout.AsDuration(),
			"the cluster gets the timeout")
	}
}
