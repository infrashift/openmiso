// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package local

import (
	"github.com/infrashift/openmiso/agent/grpc-external/limiter"
	"github.com/infrashift/openmiso/agent/proxycfg"
	structs "github.com/infrashift/openmiso/agent/structs"
)

// ConfigSource wraps a proxycfg.Manager to create watches on services
// local to the agent (pre-registered by Sync).
type ConfigSource struct {
	manager ConfigManager
}

// NewConfigSource builds a ConfigSource with the given proxycfg.Manager.
func NewConfigSource(cfgMgr ConfigManager) *ConfigSource {
	return &ConfigSource{cfgMgr}
}

// Watch returns the config snapshots of a proxy service of the local state.
// It ignores the token of the xDS stream.
func (m *ConfigSource) Watch(serviceID structs.ServiceID, nodeName, _ string) (<-chan *proxycfg.ConfigSnapshot, limiter.SessionTerminatedChan, proxycfg.CancelFunc, error) {
	watchCh, cancelWatch := m.manager.Watch(proxycfg.ProxyID{
		ServiceID: serviceID,
		NodeName:  nodeName,

		// Note: this code does not set Token *on purpose*. All the watches of
		// local services use the same ACL token, whatever the token of the xDS
		// stream. The xDS server checks its token before the watch starts.
		Token: "",
	})
	return watchCh, nil, cancelWatch, nil
}
