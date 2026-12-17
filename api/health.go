// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// The health states of a check. HealthAny is not a state. It is a wildcard
// that agrees with all the states.
const (
	HealthAny      = "any"
	HealthPassing  = "passing"
	HealthWarning  = "warning"
	HealthCritical = "critical"
	HealthMaint    = "maintenance"
)

const (
	serviceHealth = "service"
	connectHealth = "connect"
	ingressHealth = "ingress"
)

const (
	// NodeMaint is the special key set by a node in maintenance mode.
	NodeMaint = "_node_maintenance"

	// ServiceMaintPrefix is the prefix for a service in maintenance mode.
	ServiceMaintPrefix = "_service_maintenance:"
)

// HealthCheck is one health check.
type HealthCheck struct {
	Node        string
	CheckID     string
	Name        string
	Status      string
	Notes       string
	Output      string
	ServiceID   string
	ServiceName string
	ServiceTags []string
	Type        string
	Namespace   string `json:",omitempty"`
	Partition   string `json:",omitempty"`
	ExposedPort int
	PeerName    string `json:",omitempty"`

	Definition HealthCheckDefinition

	CreateIndex uint64
	ModifyIndex uint64
}

// HealthCheckDefinition holds the data that tells how a health check
// runs.
type HealthCheckDefinition struct {
	HTTP                                   string
	Header                                 map[string][]string
	Method                                 string
	Body                                   string
	TLSServerName                          string
	TLSSkipVerify                          bool
	TCP                                    string
	TCPUseTLS                              bool
	UDP                                    string
	GRPC                                   string
	OSService                              string
	GRPCUseTLS                             bool
	IntervalDuration                       time.Duration `json:"-"`
	TimeoutDuration                        time.Duration `json:"-"`
	DeregisterCriticalServiceAfterDuration time.Duration `json:"-"`

	// These are the old fields. Consul 1.4.1 replaced them with the
	// time.Duration fields above. Use the time.Duration fields.
	Interval                       ReadableDuration
	Timeout                        ReadableDuration
	DeregisterCriticalServiceAfter ReadableDuration
}

// MarshalJSON encodes the definition. It writes the durations as text. A
// time.Duration field that is not zero replaces its old field.
func (d *HealthCheckDefinition) MarshalJSON() ([]byte, error) {
	type Alias HealthCheckDefinition
	out := &struct {
		Interval                       string
		Timeout                        string
		DeregisterCriticalServiceAfter string
		*Alias
	}{
		Interval:                       d.Interval.String(),
		Timeout:                        d.Timeout.String(),
		DeregisterCriticalServiceAfter: d.DeregisterCriticalServiceAfter.String(),
		Alias:                          (*Alias)(d),
	}

	if d.IntervalDuration != 0 {
		out.Interval = d.IntervalDuration.String()
	} else if d.Interval != 0 {
		out.Interval = d.Interval.String()
	}
	if d.TimeoutDuration != 0 {
		out.Timeout = d.TimeoutDuration.String()
	} else if d.Timeout != 0 {
		out.Timeout = d.Timeout.String()
	}
	if d.DeregisterCriticalServiceAfterDuration != 0 {
		out.DeregisterCriticalServiceAfter = d.DeregisterCriticalServiceAfterDuration.String()
	} else if d.DeregisterCriticalServiceAfter != 0 {
		out.DeregisterCriticalServiceAfter = d.DeregisterCriticalServiceAfter.String()
	}

	return json.Marshal(out)
}

// UnmarshalJSON decodes the definition. Each duration can be a text, for
// example `10s`, or a number of nanoseconds. If a time.Duration field is not
// in data, it gets the value of its old field.
func (d *HealthCheckDefinition) UnmarshalJSON(data []byte) error {
	type Alias HealthCheckDefinition
	aux := &struct {
		IntervalDuration                       interface{}
		TimeoutDuration                        interface{}
		DeregisterCriticalServiceAfterDuration interface{}
		*Alias
	}{
		Alias: (*Alias)(d),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	// Set the time.Duration field and the old ReadableDuration field.
	if err := setCheckDuration(aux.IntervalDuration, &d.IntervalDuration, &d.Interval); err != nil {
		return err
	}
	if err := setCheckDuration(aux.TimeoutDuration, &d.TimeoutDuration, &d.Timeout); err != nil {
		return err
	}
	return setCheckDuration(aux.DeregisterCriticalServiceAfterDuration,
		&d.DeregisterCriticalServiceAfterDuration, &d.DeregisterCriticalServiceAfter)
}

// setCheckDuration sets dur and old from raw, the decoded JSON value of a
// time.Duration field. If raw is nil, dur gets the value of old. A raw value
// that is not a text or a number is an error. Before, the function ignored it
// and set old to 0, so the function lost a valid old value in the same JSON.
func setCheckDuration(raw interface{}, dur *time.Duration, old *ReadableDuration) error {
	switch v := raw.(type) {
	case nil:
		*dur = time.Duration(*old)
		return nil
	case string:
		parsed, err := time.ParseDuration(v)
		if err != nil {
			return err
		}
		*dur = parsed
	case float64:
		*dur = time.Duration(v)
	default:
		return fmt.Errorf("a duration must be a text or a number, not %T", raw)
	}
	*old = ReadableDuration(*dur)
	return nil
}

// HealthChecks is a list of health checks.
type HealthChecks []*HealthCheck

// AggregatedStatus returns one status for all the health checks. An entry
// can have many service checks and node checks. The status with the highest
// priority in this list is the result:
//
//	maintenance > critical > warning > passing
//
// An empty list gives `passing`. A check with an unknown status gives an
// empty result.
func (c HealthChecks) AggregatedStatus() string {
	var passing, warning, critical, maintenance bool
	for _, check := range c {
		id := check.CheckID
		if id == NodeMaint || strings.HasPrefix(id, ServiceMaintPrefix) {
			maintenance = true
			continue
		}

		switch check.Status {
		case HealthPassing:
			passing = true
		case HealthWarning:
			warning = true
		case HealthCritical:
			critical = true
		default:
			return ""
		}
	}

	switch {
	case maintenance:
		return HealthMaint
	case critical:
		return HealthCritical
	case warning:
		return HealthWarning
	case passing:
		return HealthPassing
	default:
		return HealthPassing
	}
}

// ServiceEntry is a service instance with its node and its health checks.
type ServiceEntry struct {
	Node    *Node
	Service *AgentService
	Checks  HealthChecks
}

// Health gives access to the health endpoints.
type Health struct {
	c *Client
}

// Health returns a handle to the health endpoints.
func (c *Client) Health() *Health {
	return &Health{c}
}

// Node returns the health checks of the node.
func (h *Health) Node(node string, q *QueryOptions) (HealthChecks, *QueryMeta, error) {
	var out HealthChecks
	qm, err := h.c.query("/v1/health/node/"+node, &out, q)
	if err != nil {
		return nil, nil, err
	}
	return out, qm, nil
}

// Checks returns the health checks of the service.
func (h *Health) Checks(service string, q *QueryOptions) (HealthChecks, *QueryMeta, error) {
	var out HealthChecks
	qm, err := h.c.query("/v1/health/checks/"+service, &out, q)
	if err != nil {
		return nil, nil, err
	}
	return out, qm, nil
}

// Service returns the instances of the service with their nodes and health
// checks. If tag is not empty, the server returns only the instances with the
// tag. If passingOnly is true, the server returns only the instances whose
// checks all have the status `passing`.
func (h *Health) Service(service, tag string, passingOnly bool, q *QueryOptions) ([]*ServiceEntry, *QueryMeta, error) {
	return h.service(service, singleTag(tag), passingOnly, q, serviceHealth)
}

// ServiceMultipleTags is like Service, but it returns only the instances that
// have all the tags.
func (h *Health) ServiceMultipleTags(service string, tags []string, passingOnly bool, q *QueryOptions) ([]*ServiceEntry, *QueryMeta, error) {
	return h.service(service, tags, passingOnly, q, serviceHealth)
}

// Connect is like Service, but it returns only the Connect-enabled instances.
// Each entry has the address that a Connect client connects to. This address
// can be a proxy in front of the service. If passingOnly is true, the server
// returns only the instances where the service and its proxy are healthy.
func (h *Health) Connect(service, tag string, passingOnly bool, q *QueryOptions) ([]*ServiceEntry, *QueryMeta, error) {
	return h.service(service, singleTag(tag), passingOnly, q, connectHealth)
}

// ConnectMultipleTags is like Connect, but it returns only the instances that
// have all the tags.
func (h *Health) ConnectMultipleTags(service string, tags []string, passingOnly bool, q *QueryOptions) ([]*ServiceEntry, *QueryMeta, error) {
	return h.service(service, tags, passingOnly, q, connectHealth)
}

// Ingress is like Connect, but it returns the ingress gateways that link to
// the service.
func (h *Health) Ingress(service string, passingOnly bool, q *QueryOptions) ([]*ServiceEntry, *QueryMeta, error) {
	return h.service(service, nil, passingOnly, q, ingressHealth)
}

// service sends the query of Service, Connect or Ingress. healthType selects
// the endpoint.
func (h *Health) service(service string, tags []string, passingOnly bool, q *QueryOptions, healthType string) ([]*ServiceEntry, *QueryMeta, error) {
	var path string
	switch healthType {
	case connectHealth:
		path = "/v1/health/connect/" + service
	case ingressHealth:
		path = "/v1/health/ingress/" + service
	default:
		path = "/v1/health/service/" + service
	}

	r := h.c.newRequest(http.MethodGet, path)
	r.setQueryOptions(q)
	for _, tag := range tags {
		r.params.Add("tag", tag)
	}
	if passingOnly {
		r.params.Set(HealthPassing, "1")
	}
	rtt, resp, err := h.c.doRequest(r)
	if err != nil {
		return nil, nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, nil, err
	}

	qm := &QueryMeta{}
	parseQueryMeta(resp, qm)
	qm.RequestTime = rtt

	var out []*ServiceEntry
	if err := decodeBody(resp, &out); err != nil {
		return nil, nil, err
	}
	return out, qm, nil
}

// State returns all the checks in the state. The state `any` returns all the
// checks. The state `maintenance` is not permitted.
func (h *Health) State(state string, q *QueryOptions) (HealthChecks, *QueryMeta, error) {
	switch state {
	case HealthAny, HealthWarning, HealthCritical, HealthPassing:
	default:
		return nil, nil, fmt.Errorf("unsupported state: %v", state)
	}
	var out HealthChecks
	qm, err := h.c.query("/v1/health/state/"+state, &out, q)
	if err != nil {
		return nil, nil, err
	}
	return out, qm, nil
}
