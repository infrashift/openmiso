// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package reporting

import (
	"log/slog"
	"sync"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

type ReportingManager struct {
	logger         *slog.Logger
	server         ServerDelegate
	stateProvider  StateDelegate
	tickerInterval time.Duration
	EntDeps
	sync.RWMutex
}

const (
	SystemMetadataReportingProcessID = "reporting-process-id"
	ReportingInterval                = 1 * time.Hour
)

//go:generate mockery --name ServerDelegate --inpackage
type ServerDelegate interface {
	GetSystemMetadata(key string) (string, error)
	SetSystemMetadataKey(key, val string) error
	IsLeader() bool
}

type StateDelegate interface {
	NodeUsage() (uint64, state.NodeUsage, error)
	ServiceUsage(ws memdb.WatchSet) (uint64, structs.ServiceUsage, error)
}

// NewReportingManager returns a ReportingManager that logs to logger.
func NewReportingManager(logger *slog.Logger, deps EntDeps, server ServerDelegate, stateProvider StateDelegate) *ReportingManager {
	rm := &ReportingManager{
		logger:         logging.Named(logger, "reporting"),
		server:         server,
		stateProvider:  stateProvider,
		tickerInterval: ReportingInterval,
	}
	err := rm.initEnterpriseReporting(deps)
	if err != nil {
		rm.logger.Error("Error initializing reporting manager", "error", err)
		return nil
	}
	return rm
}
