// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
)

// secretsFromSnapshot returns the "secrets" of the snapshot in the
// format of the xDS API
func (s *ResourceGenerator) secretsFromSnapshot(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	if cfgSnap == nil {
		return nil, errors.New("nil config given")
	}

	switch cfgSnap.Kind {
	case structs.ServiceKindConnectProxy,
		structs.ServiceKindTerminatingGateway,
		structs.ServiceKindMeshGateway,
		structs.ServiceKindIngressGateway,
		structs.ServiceKindAPIGateway:
		return nil, nil
	default:
		return nil, fmt.Errorf("invalid service kind: %v", cfgSnap.Kind)
	}
}
