// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"
)

// AutopilotConfiguration is the configuration of Autopilot. Autopilot does
// some operator tasks for the servers, for example it removes failed servers
// from the Raft quorum.
type AutopilotConfiguration struct {
	// CleanupDeadServers removes dead servers from the Raft peer list when a
	// new server joins.
	CleanupDeadServers bool

	// LastContactThreshold is the maximum time that a server can be without
	// contact with the leader. After this time, the server is not healthy.
	LastContactThreshold *ReadableDuration

	// MaxTrailingLogs is the maximum number of Raft log entries that a
	// server can be behind. After this number, the server is not healthy.
	MaxTrailingLogs uint64

	// MinQuorum is the minimum number of servers in the cluster. Autopilot
	// removes dead servers only above this number.
	MinQuorum uint

	// ServerStabilizationTime is the minimum time that a server must be
	// stable and healthy before Autopilot adds it to the cluster. It applies
	// only to Raft protocol version 3 or higher.
	ServerStabilizationTime *ReadableDuration

	// RedundancyZoneTag is the node tag that puts the servers into
	// redundancy zones. If it is empty, the redundancy zones are off. Only
	// Consul Enterprise uses it.
	RedundancyZoneTag string

	// DisableUpgradeMigration stops the automatic upgrades of Autopilot. An
	// automatic upgrade waits for enough servers of the new version, and then
	// it promotes them to voters. Only Consul Enterprise uses it.
	DisableUpgradeMigration bool

	// UpgradeVersionTag is the node tag that gives the version for the
	// automatic upgrades. If it is empty, Autopilot uses the Consul version.
	// Only Consul Enterprise uses it.
	UpgradeVersionTag string

	// CreateIndex is the index of the create of this configuration. Do not
	// change it.
	CreateIndex uint64

	// ModifyIndex is the index of the last change of the configuration. A
	// read sets it. AutopilotCASConfiguration uses it for a check-and-set
	// write, which fails if a different write changed the configuration
	// after the read.
	ModifyIndex uint64
}

// NewAutopilotConfiguration returns an AutopilotConfiguration with the
// default values of the Autopilot parameters of the HTTP API.
func NewAutopilotConfiguration() AutopilotConfiguration {
	cfg := AutopilotConfiguration{
		CleanupDeadServers:      true,
		LastContactThreshold:    NewReadableDuration(200 * time.Millisecond),
		MaxTrailingLogs:         250,
		MinQuorum:               0,
		ServerStabilizationTime: NewReadableDuration(10 * time.Second),
		RedundancyZoneTag:       "",
		DisableUpgradeMigration: false,
		UpgradeVersionTag:       "",
	}

	return cfg
}

// ServerHealth is the health of a server, as the leader sees it.
type ServerHealth struct {
	// ID is the Raft ID of the server.
	ID string

	// Name is the node name of the server.
	Name string

	// Address is the address of the server.
	Address string

	// SerfStatus is the status of the Serf health check of the server.
	SerfStatus string

	// Version is the Consul version of the server.
	Version string

	// Leader is true if the server is the leader.
	Leader bool

	// LastContact is the time since the last contact of the node with the
	// leader.
	LastContact *ReadableDuration

	// LastTerm is the highest leader term in the Raft log of the server.
	LastTerm uint64

	// LastIndex is the last log index in the Raft log of the server.
	LastIndex uint64

	// Healthy is true if the server is healthy for the current Autopilot
	// configuration.
	Healthy bool

	// Voter is true if the server is a voter.
	Voter bool

	// StableSince is the last time that the Healthy value of the server
	// changed.
	StableSince time.Time
}

// OperatorHealthReply is the health of the cluster.
type OperatorHealthReply struct {
	// Healthy is true if all the servers in the cluster are healthy.
	Healthy bool

	// FailureTolerance is the number of healthy servers that the cluster can
	// lose without an outage.
	FailureTolerance int

	// Servers contains the health of each server.
	Servers []ServerHealth
}

// AutopilotState is the state of Autopilot and of the servers.
type AutopilotState struct {
	Healthy                    bool
	FailureTolerance           int
	OptimisticFailureTolerance int

	Servers         map[string]AutopilotServer
	Leader          string
	Voters          []string
	ReadReplicas    []string                 `json:",omitempty"`
	RedundancyZones map[string]AutopilotZone `json:",omitempty"`
	Upgrade         *AutopilotUpgrade        `json:",omitempty"`
}

// AutopilotServer is the Autopilot state of a server.
type AutopilotServer struct {
	ID             string
	Name           string
	Address        string
	NodeStatus     string
	Version        string
	LastContact    *ReadableDuration
	LastTerm       uint64
	LastIndex      uint64
	Healthy        bool
	StableSince    time.Time
	RedundancyZone string `json:",omitempty"`
	UpgradeVersion string `json:",omitempty"`
	ReadReplica    bool
	Status         AutopilotServerStatus
	Meta           map[string]string
	NodeType       AutopilotServerType
}

// AutopilotServerStatus is the Raft status of a server.
type AutopilotServerStatus string

// The Raft statuses of a server.
const (
	AutopilotServerNone     AutopilotServerStatus = "none"
	AutopilotServerLeader   AutopilotServerStatus = "leader"
	AutopilotServerVoter    AutopilotServerStatus = "voter"
	AutopilotServerNonVoter AutopilotServerStatus = "non-voter"
	AutopilotServerStaging  AutopilotServerStatus = "staging"
)

// AutopilotServerType is the type of a server.
type AutopilotServerType string

// The types of a server.
const (
	AutopilotTypeVoter          AutopilotServerType = "voter"
	AutopilotTypeReadReplica    AutopilotServerType = "read-replica"
	AutopilotTypeZoneVoter      AutopilotServerType = "zone-voter"
	AutopilotTypeZoneExtraVoter AutopilotServerType = "zone-extra-voter"
	AutopilotTypeZoneStandby    AutopilotServerType = "zone-standby"
)

// AutopilotZone is the state of a redundancy zone.
type AutopilotZone struct {
	Servers          []string
	Voters           []string
	FailureTolerance int
}

// AutopilotZoneUpgradeVersions are the servers of a redundancy zone, by
// version.
type AutopilotZoneUpgradeVersions struct {
	TargetVersionVoters    []string `json:",omitempty"`
	TargetVersionNonVoters []string `json:",omitempty"`
	OtherVersionVoters     []string `json:",omitempty"`
	OtherVersionNonVoters  []string `json:",omitempty"`
}

// AutopilotUpgrade is the state of an automatic upgrade.
type AutopilotUpgrade struct {
	Status                    AutopilotUpgradeStatus
	TargetVersion             string                                  `json:",omitempty"`
	TargetVersionVoters       []string                                `json:",omitempty"`
	TargetVersionNonVoters    []string                                `json:",omitempty"`
	TargetVersionReadReplicas []string                                `json:",omitempty"`
	OtherVersionVoters        []string                                `json:",omitempty"`
	OtherVersionNonVoters     []string                                `json:",omitempty"`
	OtherVersionReadReplicas  []string                                `json:",omitempty"`
	RedundancyZones           map[string]AutopilotZoneUpgradeVersions `json:",omitempty"`
}

// AutopilotUpgradeStatus is the status of an automatic upgrade.
type AutopilotUpgradeStatus string

const (
	// AutopilotUpgradeIdle is the status when no upgrade is in progress.
	AutopilotUpgradeIdle AutopilotUpgradeStatus = "idle"

	// AutopilotUpgradeAwaitNewVoters is the status when the cluster needs
	// more servers of the target version before the promotions start.
	AutopilotUpgradeAwaitNewVoters AutopilotUpgradeStatus = "await-new-voters"

	// AutopilotUpgradePromoting is the status when Autopilot promotes the
	// servers of the target version.
	AutopilotUpgradePromoting AutopilotUpgradeStatus = "promoting"

	// AutopilotUpgradeDemoting is the status when Autopilot demotes the
	// servers of a different version.
	AutopilotUpgradeDemoting AutopilotUpgradeStatus = "demoting"

	// AutopilotUpgradeLeaderTransfer is the status when Autopilot moves the
	// leadership from a server of an old version to a server of the target
	// version.
	AutopilotUpgradeLeaderTransfer AutopilotUpgradeStatus = "leader-transfer"

	// AutopilotUpgradeAwaitNewServers is the status after Autopilot moved the
	// leadership and demoted the servers of the other versions. The cluster
	// needs more servers of the target version to replace them.
	AutopilotUpgradeAwaitNewServers AutopilotUpgradeStatus = "await-new-servers"

	// AutopilotUpgradeAwaitServerRemoval is the status when Autopilot waits
	// until the operator removes the servers of the other versions.
	AutopilotUpgradeAwaitServerRemoval AutopilotUpgradeStatus = "await-server-removal"

	// AutopilotUpgradeDisabled is the status when the Autopilot
	// configuration turns off the automatic upgrades.
	AutopilotUpgradeDisabled AutopilotUpgradeStatus = "disabled"
)

// ReadableDuration is a duration that the JSON encoder writes as a duration
// text, for example "10s".
type ReadableDuration time.Duration

// NewReadableDuration returns a pointer to dur as a ReadableDuration.
func NewReadableDuration(dur time.Duration) *ReadableDuration {
	d := ReadableDuration(dur)
	return &d
}

// String returns the duration text of d.
func (d *ReadableDuration) String() string {
	return d.Duration().String()
}

// Duration returns d as a time.Duration. It returns 0 for a nil d.
func (d *ReadableDuration) Duration() time.Duration {
	if d == nil {
		return time.Duration(0)
	}
	return time.Duration(*d)
}

// MarshalJSON encodes d as a JSON string with the duration text.
func (d *ReadableDuration) MarshalJSON() ([]byte, error) {
	return []byte(strconv.Quote(d.Duration().String())), nil
}

// UnmarshalJSON decodes d from a JSON string with a duration text, or from
// a JSON number of nanoseconds.
func (d *ReadableDuration) UnmarshalJSON(raw []byte) error {
	if d == nil {
		return errors.New("cannot unmarshal to nil pointer")
	}

	str := string(raw)
	if len(str) >= 2 && str[0] == '"' && str[len(str)-1] == '"' {
		dur, err := time.ParseDuration(str[1 : len(str)-1])
		if err != nil {
			return err
		}
		*d = ReadableDuration(dur)
		return nil
	}

	v, err := strconv.ParseFloat(str, 64)
	if err != nil {
		return err
	}
	*d = ReadableDuration(time.Duration(v))
	return nil
}

// AutopilotGetConfiguration returns the current Autopilot configuration.
func (op *Operator) AutopilotGetConfiguration(q *QueryOptions) (*AutopilotConfiguration, error) {
	out, _, err := queryPointer[AutopilotConfiguration](q.Context(), op.c, "/v1/operator/autopilot/configuration", nil, q)
	return out, err
}

// AutopilotSetConfiguration writes the Autopilot configuration.
func (op *Operator) AutopilotSetConfiguration(conf *AutopilotConfiguration, q *WriteOptions) error {
	_, err := op.c.send(q.Context(), http.MethodPut, "/v1/operator/autopilot/configuration", conf, nil, q)
	return err
}

// AutopilotCASConfiguration writes the Autopilot configuration only if its
// ModifyIndex is conf.ModifyIndex. It returns true if the server wrote it.
func (op *Operator) AutopilotCASConfiguration(conf *AutopilotConfiguration, q *WriteOptions) (bool, error) {
	r := op.c.newRequest(http.MethodPut, "/v1/operator/autopilot/configuration")
	r.setWriteOptions(q)
	r.params.Set(string(KVCAS), strconv.FormatUint(conf.ModifyIndex, 10))
	r.obj = conf
	res, _, err := op.c.doBoolRequest(r)
	return res, err
}

// AutopilotServerHealth returns the health of the cluster and of each
// server.
func (op *Operator) AutopilotServerHealth(q *QueryOptions) (*OperatorHealthReply, error) {
	r := op.c.newRequest(http.MethodGet, "/v1/operator/autopilot/health")
	r.setQueryOptions(q)

	_, resp, err := op.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	// The server sends the status 429 when the cluster is not healthy. The
	// body is the same.
	if err := requireHTTPCodes(resp, http.StatusOK, http.StatusTooManyRequests); err != nil {
		return nil, err
	}

	var out OperatorHealthReply
	if err := decodeBody(resp, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AutopilotState returns the state of Autopilot and of the servers.
func (op *Operator) AutopilotState(q *QueryOptions) (*AutopilotState, error) {
	out, _, err := queryPointer[AutopilotState](q.Context(), op.c, "/v1/operator/autopilot/state", nil, q)
	return out, err
}
