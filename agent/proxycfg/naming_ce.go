// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// UpstreamIDString encodes the parts of an upstream ID into a string.
// The name has the namespace in the form of structs.NamespacedString
// (ADR-0024).
func UpstreamIDString(typ, dc, name string, entMeta *acl.EnterpriseMeta, peerName string) string {
	ret := structs.NamespacedString(name, entMeta)

	if peerName != "" {
		ret += "?peer=" + peerName
	} else if dc != "" {
		ret += "?dc=" + dc
	}

	if typ == "" || typ == structs.UpstreamDestTypeService {
		return ret
	}

	return typ + ":" + ret
}

// parseInnerUpstreamIDString reads the name and the namespace of an
// upstream ID string (ADR-0024).
func parseInnerUpstreamIDString(input string) (string, *acl.EnterpriseMeta) {
	return structs.ParseNamespacedString(input)
}

// enterpriseIdentifierPrefix gives "<namespace>/" outside the default
// namespace, so that the Envoy names of two upstreams with the same name
// in two namespaces differ (ADR-0024).
func (u *UpstreamID) enterpriseIdentifierPrefix() string {
	if ns := u.NamespaceOrEmpty(); ns != "" {
		return ns + "/"
	}
	return ""
}
