// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"fmt"
	"slices"
	"time"
)

// ResourceReference is a reference to a ConfigEntry. It can also refer to a
// section of that ConfigEntry. SectionName identifies the section.
type ResourceReference struct {
	// Kind is the kind of the ConfigEntry that this resource refers to.
	Kind string
	// Name is the identifier of the ConfigEntry that this resource refers to.
	Name string
	// SectionName is a generic identifier of a part of the ConfigEntry to
	// which this reference applies. The controller that uses this field
	// decides how to use it. If the controller does not use it, keep it empty.
	SectionName string

	// Partition is the partition of the config entry. Only Consul Enterprise
	// has partitions.
	Partition string `json:",omitempty"`

	// Namespace is the namespace of the config entry. Only Consul Enterprise
	// has namespaces.
	Namespace string `json:",omitempty"`
}

// ConfigEntryStatus holds the messages that the control loops calculate
// asynchronously and send back to a user.
type ConfigEntryStatus struct {
	// Conditions is the set of the condition objects of a ConfigEntry status.
	Conditions []Condition
}

// Condition holds one message and state of an object. For example, a
// ConfigEntry that refers to many other resources can have a different
// status for each of those resources.
type Condition struct {
	// Type is a value from a bounded set of types that an object can have.
	Type string
	// Status is a value from a bounded set of statuses that an object can have.
	Status ConditionStatus
	// Reason is a value from a bounded set of reasons for a given status.
	Reason string
	// Message is a message that gives more information about why a Condition
	// has a given status and reason.
	Message string
	// Resource is an optional reference to the resource to which this
	// condition applies.
	Resource *ResourceReference
	// LastTransitionTime is the time at which the controller made this
	// Condition.
	LastTransitionTime *time.Time
}

type (
	// ConditionStatus is the status of a Condition: True, False or Unknown.
	ConditionStatus string
)

// The ConditionStatus values.
const (
	// ConditionStatusTrue is the status of a condition that is true.
	ConditionStatusTrue ConditionStatus = "True"
	// ConditionStatusFalse is the status of a condition that is false.
	ConditionStatusFalse ConditionStatus = "False"
	// ConditionStatusUnknown is the status of a condition that has no known
	// value.
	ConditionStatusUnknown ConditionStatus = "Unknown"
)

// GatewayConditionType is a type of condition of a Gateway. Use this type
// with the GatewayStatus.Conditions field.
type GatewayConditionType string

// GatewayConditionReason defines the set of reasons that tell why a Gateway
// condition type has a given status.
type GatewayConditionReason string

// These gateway condition types and reasons come directly from the k8s spec.
const (
	// GatewayConditionAccepted is true when the Gateway is syntactically and
	// semantically valid. The controller that manages the Gateway can then make
	// some configuration in the data plane. This condition does not tell if
	// the configuration is in the data plane.
	//
	// The possible reasons for this condition to be True are:
	//
	// * "Accepted"
	//
	// The possible reasons for this condition to be False are:
	//
	// * InvalidCertificates
	//
	GatewayConditionAccepted GatewayConditionType = "Accepted"

	// GatewayReasonAccepted is the reason of the "Accepted" condition when the
	// condition is True.
	GatewayReasonAccepted GatewayConditionReason = "Accepted"

	// GatewayReasonInvalidCertificates is the reason of the "Accepted"
	// condition when the gateway has many certificates that are not valid and
	// cannot bind to a route.
	GatewayReasonInvalidCertificates GatewayConditionReason = "InvalidCertificates"

	// GatewayConditionConflicted tells that the gateway cannot resolve the
	// specification requirements of this Listener because they conflict. If a
	// Listener has a conflict, do not configure its network port on network
	// elements.
	//
	// The possible reasons for this condition to be true are:
	//
	// * "RouteConflict"
	//
	// The possible reasons for this condition to be False are:
	//
	// * "NoConflict"
	//
	// Controllers can raise this condition with other reasons, but they must
	// prefer the reasons in the list above to improve interoperability.
	GatewayConditionConflicted GatewayConditionType = "Conflicted"
	// GatewayReasonNoConflict is the reason of the "Conflicted" condition when
	// the condition is False.
	GatewayReasonNoConflict GatewayConditionReason = "NoConflict"
	// GatewayReasonRouteConflict is the reason of the "Conflicted" condition
	// when the route has a conflict. An example is a TCPListener that tries to
	// bind to two routes.
	GatewayReasonRouteConflict GatewayConditionReason = "RouteConflict"

	// GatewayConditionResolvedRefs tells if the controller can resolve all
	// the object references of the Gateway. When the controller sets this
	// condition to False, it must give a ResourceReference to the Listener
	// with the incorrect configuration.
	//
	// The possible reasons for this condition to be true are:
	//
	// * "ResolvedRefs"
	//
	// The possible reasons for this condition to be False are:
	//
	// * "InvalidCertificateRef"
	// * "InvalidRouteKinds"
	// * "RefNotPermitted"
	//
	GatewayConditionResolvedRefs GatewayConditionType = "ResolvedRefs"

	// GatewayReasonResolvedRefs is the reason of the "ResolvedRefs" condition
	// when the condition is true.
	GatewayReasonResolvedRefs GatewayConditionReason = "ResolvedRefs"

	// GatewayListenerReasonInvalidCertificateRef is a reason of the
	// "ResolvedRefs" condition. A Listener gets this reason when its TLS
	// configuration has a TLS CertificateRef that is not valid or does not
	// exist.
	// A CertificateRef is not valid when it refers to a resource or kind that
	// does not exist or has no support. It is also not valid when the data in
	// that resource has an incorrect format.
	// Use this reason only for a permitted reference. A reference to an object
	// in the namespace of the Gateway has permission. A reference to a
	// different namespace has permission when a ReferenceGrant explicitly
	// permits it.
	// If the reference has no permission, use the reason RefNotPermitted.
	GatewayListenerReasonInvalidCertificateRef GatewayConditionReason = "InvalidCertificateRef"
)

// validGatewayConditionReasons returns the valid reasons of each gateway
// condition type and status.
func validGatewayConditionReasons() map[GatewayConditionType]map[ConditionStatus][]GatewayConditionReason {
	return map[GatewayConditionType]map[ConditionStatus][]GatewayConditionReason{
		GatewayConditionAccepted: {
			ConditionStatusTrue: {
				GatewayReasonAccepted,
			},
			ConditionStatusFalse: {
				GatewayReasonInvalidCertificates,
			},
			ConditionStatusUnknown: {},
		},
		GatewayConditionConflicted: {
			ConditionStatusTrue: {
				GatewayReasonRouteConflict,
			},
			ConditionStatusFalse: {
				GatewayReasonNoConflict,
			},
			ConditionStatusUnknown: {},
		},
		GatewayConditionResolvedRefs: {
			ConditionStatusTrue: {
				GatewayReasonResolvedRefs,
			},
			ConditionStatusFalse: {
				GatewayListenerReasonInvalidCertificateRef,
			},
			ConditionStatusUnknown: {},
		},
	}
}

// ValidateGatewayConditionReason returns an error if the reason is not valid
// for the gateway condition type name and the status.
func ValidateGatewayConditionReason(name GatewayConditionType, status ConditionStatus, reason GatewayConditionReason) error {
	if err := checkConditionStatus(status); err != nil {
		return err
	}

	reasons, ok := validGatewayConditionReasons()[name]
	if !ok {
		return fmt.Errorf("unrecognized GatewayConditionType %q", name)
	}

	reasonsForStatus, ok := reasons[status]
	if !ok {
		return fmt.Errorf("unrecognized ConditionStatus %q", status)
	}

	if !slices.Contains(reasonsForStatus, reason) {
		return fmt.Errorf("gateway condition reason %q not allowed for gateway condition type %q with status %q", reason, name, status)
	}
	return nil
}

// RouteConditionType is a type of condition for a route.
type RouteConditionType string

// RouteConditionReason is a reason for a route condition.
type RouteConditionReason string

// These route condition types and reasons come from the k8s spec. The
// exceptions are "RouteReasonInvalidDiscoveryChain" and
// "NoUpstreamServicesTargeted".
const (
	// RouteConditionAccepted tells if a Gateway accepts or rejects the route,
	// and why.
	//
	// The possible reasons for this condition to be true are:
	//
	// * "Accepted"
	//
	// The possible reasons for this condition to be False are:
	//
	// * "InvalidDiscoveryChain"
	// * "NoUpstreamServicesTargeted"
	//
	//
	// Controllers can raise this condition with other reasons, but they must
	// prefer the reasons in the list above to improve interoperability.
	RouteConditionAccepted RouteConditionType = "Accepted"

	// RouteReasonAccepted is the reason of the "Accepted" condition when the
	// Gateway accepts the Route.
	RouteReasonAccepted RouteConditionReason = "Accepted"

	// RouteReasonInvalidDiscoveryChain is the reason of the "Accepted"
	// condition when the discovery chain of the route is not valid. Examples
	// are a protocol that is not valid, or a discovery chain that does not
	// compile.
	RouteReasonInvalidDiscoveryChain RouteConditionReason = "InvalidDiscoveryChain"

	// RouteReasonNoUpstreamServicesTargeted is the reason of the "Accepted"
	// condition when the route has no upstream service as a target.
	RouteReasonNoUpstreamServicesTargeted RouteConditionReason = "NoUpstreamServicesTargeted"
)

// These route condition types and reasons are specific to Consul.
const (
	// RouteConditionBound tells if the route can bind to the Listener on the
	// gateway.
	// The possible reasons for this condition to be true are:
	//
	// * "Bound"
	//
	// The possible reasons for this condition to be false are:
	//
	// * "FailedToBind"
	// * "GatewayNotFound"
	//
	RouteConditionBound RouteConditionType = "Bound"

	// RouteReasonBound is the reason of the "Bound" condition when the
	// condition is true.
	RouteReasonBound RouteConditionReason = "Bound"

	// RouteReasonFailedToBind is the reason of the "Bound" condition when the
	// route cannot bind to the gateway.
	RouteReasonFailedToBind RouteConditionReason = "FailedToBind"

	// RouteReasonGatewayNotFound is the reason of the "Bound" condition when
	// the route cannot find the gateway.
	RouteReasonGatewayNotFound RouteConditionReason = "GatewayNotFound"
)

// validRouteConditionReasons returns the valid reasons of each route
// condition type and status.
func validRouteConditionReasons() map[RouteConditionType]map[ConditionStatus][]RouteConditionReason {
	return map[RouteConditionType]map[ConditionStatus][]RouteConditionReason{
		RouteConditionAccepted: {
			ConditionStatusTrue: {
				RouteReasonAccepted,
			},
			ConditionStatusFalse: {
				RouteReasonInvalidDiscoveryChain,
				RouteReasonNoUpstreamServicesTargeted,
			},
			ConditionStatusUnknown: {},
		},
		RouteConditionBound: {
			ConditionStatusTrue: {
				RouteReasonBound,
			},
			ConditionStatusFalse: {
				RouteReasonGatewayNotFound,
				RouteReasonFailedToBind,
			},
			ConditionStatusUnknown: {},
		},
	}
}

// ValidateRouteConditionReason returns an error if the reason is not valid
// for the route condition type name and the status.
func ValidateRouteConditionReason(name RouteConditionType, status ConditionStatus, reason RouteConditionReason) error {
	if err := checkConditionStatus(status); err != nil {
		return err
	}

	reasons, ok := validRouteConditionReasons()[name]
	if !ok {
		return fmt.Errorf("unrecognized RouteConditionType %s", name)
	}

	reasonsForStatus, ok := reasons[status]
	if !ok {
		return fmt.Errorf("unrecognized ConditionStatus %s", status)
	}

	if !slices.Contains(reasonsForStatus, reason) {
		return fmt.Errorf("route condition reason %s not allowed for route condition type %s with status %s", reason, name, status)
	}

	return nil
}

// checkConditionStatus returns an error if status is not True, False or
// Unknown.
func checkConditionStatus(status ConditionStatus) error {
	switch status {
	case ConditionStatusTrue, ConditionStatusFalse, ConditionStatusUnknown:
		return nil
	default:
		return fmt.Errorf("unrecognized condition status: %q", status)
	}
}
