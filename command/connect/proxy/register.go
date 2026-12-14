// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxy

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-hclog"

	"github.com/infrashift/openmiso/api"
)

const (
	// RegisterReconcilePeriod is the interval at which the monitor compares
	// the expected service state with the state on the remote server. If
	// they are different, the monitor registers the service again.
	RegisterReconcilePeriod = 30 * time.Second

	// RegisterTTLPeriod is the TTL setting for the health check of the
	// service. The monitor passes the health check three times in each
	// period. So it can recover from failures.
	RegisterTTLPeriod = 30 * time.Second
)

// RegisterMonitor registers the proxy with the local agent. The service has
// a TTL health check, and the monitor keeps that check alive.
//
// Use NewRegisterMonitor to make this struct. Do not allocate it directly.
// If you do not call NewRegisterMonitor, the monitor causes panics.
type RegisterMonitor struct {
	// Logger is the logger for the monitor.
	Logger hclog.Logger

	// Client is the API client to a specific agent. The monitor registers
	// the service with this agent.
	Client *api.Client

	// Service is the name of the service behind the proxy.
	Service string

	// LocalAddress and LocalPort are the address and port of the proxy
	// itself, NOT of the service behind the proxy.
	LocalAddress string
	LocalPort    int

	// IDSuffix is a unique ID at the end of the service ID. It helps to make
	// the service ID unique. The default service ID is the name of the
	// service behind the proxy, followed by "-proxy".
	IDSuffix string

	// These fields set the time periods. The default constants tell more
	// about each value.
	ReconcilePeriod time.Duration
	TTLPeriod       time.Duration

	// lock protects all internal state of the monitor. Get lock before you
	// read or write that state. cond is a condition variable on lock. The
	// monitor broadcasts on cond when runState changes.
	lock *sync.Mutex
	cond *sync.Cond

	// runState is the current state of the monitor. Get lock before you read
	// this value. Wait on cond for changes to this value.
	runState registerRunState
}

// registerRunState is the state of the RegisterMonitor.
//
// This is a basic state machine with these transitions:
//
//   - idle     => running, stopped
//   - running  => stopping, stopped
//   - stopping => stopped
//   - stopped  => <>
type registerRunState uint8

const (
	registerStateIdle registerRunState = iota
	registerStateRunning
	registerStateStopping
	registerStateStopped
)

// NewRegisterMonitor makes a RegisterMonitor. After this, set the exported
// fields as necessary. To start the monitor, call Run in a goroutine.
func NewRegisterMonitor(logger hclog.Logger) *RegisterMonitor {
	var lock sync.Mutex

	if logger == nil {
		logger = hclog.New(&hclog.LoggerOptions{})
	}
	return &RegisterMonitor{
		Logger:          logger, // default logger
		ReconcilePeriod: RegisterReconcilePeriod,
		TTLPeriod:       RegisterTTLPeriod,
		lock:            &lock,
		cond:            sync.NewCond(&lock),
	}
}

// Run keeps the agent up to date with the state of this proxy. Call it in a
// goroutine. If the registration fails, Run tries again later. Run returns
// after a call to Close.
func (r *RegisterMonitor) Run() {
	// Get the lock and set the state. The monitor can run only one time.
	// So if the state is not idle, return immediately.
	r.lock.Lock()
	if r.runState != registerStateIdle {
		r.lock.Unlock()
		return
	}
	r.runState = registerStateRunning
	r.lock.Unlock()

	// Start a goroutine that waits for a stop request.
	stopCh := make(chan struct{})
	go r.waitStop(stopCh)

	// At exit, set the state to stopped. Then tell all Close calls that
	// wait that they can return.
	defer func() {
		r.lock.Lock()
		r.runState = registerStateStopped
		r.cond.Broadcast()
		r.lock.Unlock()
	}()

	// Do the first registration now. If it fails, the monitor tries again
	// soon.
	r.register()
	r.loop(stopCh)
}

// waitStop waits until the state changes from the run state. Then it closes
// stopCh.
func (r *RegisterMonitor) waitStop(stopCh chan<- struct{}) {
	defer close(stopCh)
	r.lock.Lock()
	defer r.lock.Unlock()

	// Wait for any state other than the run state. So each state change
	// stops the monitor, also an unexpected change.
	for r.runState == registerStateRunning {
		r.cond.Wait()
	}
}

// loop registers the service and sends the heartbeats until stopCh closes.
// Then it deregisters the service.
func (r *RegisterMonitor) loop(stopCh <-chan struct{}) {
	// Use timers for the events, not tickers. Tickers can queue events.
	reconcileTimer := time.NewTimer(r.ReconcilePeriod)
	defer reconcileTimer.Stop()
	heartbeatTimer := time.NewTimer(r.TTLPeriod / 3)
	defer heartbeatTimer.Stop()

	// semscope: allow(NASA-P10-02) the loop runs until Close closes stopCh
	for {
		select {
		case <-reconcileTimer.C:
			r.register()
			reconcileTimer.Reset(r.ReconcilePeriod)

		case <-heartbeatTimer.C:
			r.heartbeat()
			heartbeatTimer.Reset(r.TTLPeriod / 3)

		case <-stopCh:
			r.Logger.Info("stop request received, deregistering")
			r.deregister()
			return
		}
	}
}

// register asks the catalog for the registration of the service. If the
// catalog does not have it, or if it is different, register registers the
// service.
func (r *RegisterMonitor) register() {
	catalog := r.Client.Catalog()
	serviceID := r.serviceID()
	serviceName := r.serviceName()

	// Get the current state of this service from the catalog.
	var currentService *api.CatalogService
	services, _, err := catalog.Service(
		serviceName, "",
		&api.QueryOptions{AllowStale: true})
	if err == nil {
		for _, service := range services {
			if serviceID == service.ServiceID {
				currentService = service
				break
			}
		}
	}

	// If the service exists, compare it with the expected values. If they
	// are the same, do not register again.
	if currentService != nil &&
		currentService.ServiceAddress == r.LocalAddress &&
		currentService.ServicePort == r.LocalPort {
		r.Logger.Debug("service already registered, not re-registering")
		return
	}

	// Register the service.
	err = r.Client.Agent().ServiceRegister(&api.AgentServiceRegistration{
		Kind:    api.ServiceKindConnectProxy,
		ID:      serviceID,
		Name:    serviceName,
		Address: r.LocalAddress,
		Port:    r.LocalPort,
		Proxy: &api.AgentServiceConnectProxyConfig{
			DestinationServiceName: r.Service,
		},
		Check: &api.AgentServiceCheck{
			CheckID: r.checkID(),
			Name:    "proxy heartbeat",
			TTL:     "30s",
			Notes:   "Built-in proxy will heartbeat this check.",
			Status:  "passing",
		},
	})
	if err != nil {
		r.Logger.Warn("Failed to register OpenMiso service", "error", err)
		return
	}

	r.Logger.Info("registered OpenMiso service", "service", serviceID)
}

// heartbeat sets the TTL check of the service to the `passing` status.
func (r *RegisterMonitor) heartbeat() {
	// Set the health check to the `passing` status. Do not try again on failure,
	// because the monitor tries some times in each TTL period.
	if err := r.Client.Agent().PassTTL(r.checkID(), ""); err != nil {
		if !strings.Contains(err.Error(), "does not have associated") {
			r.Logger.Warn("heartbeat failed", "error", err)
		}
	}
}

// deregister deregisters the service.
func (r *RegisterMonitor) deregister() {
	// Try again some times, without backoff. This helps with short
	// problems.
	for i := 0; i < 3; i++ {
		err := r.Client.Agent().ServiceDeregister(r.serviceID())
		if err == nil {
			return
		}

		r.Logger.Warn("service deregister failed", "error", err)
		time.Sleep(500 * time.Millisecond)
	}
}

// Close stops the register goroutines and deregisters the service. After
// Close, you cannot use the monitor again. You can call Close more than one
// time, and from more than one goroutine.
func (r *RegisterMonitor) Close() error {
	r.lock.Lock()
	defer r.lock.Unlock()

	for r.runState != registerStateStopped {
		switch r.runState {
		case registerStateIdle:
			// The monitor is idle. Set it to stopped. Broadcast on the
			// condition variable, because other callers can wait on it.
			r.runState = registerStateStopped
			r.cond.Broadcast()

		case registerStateRunning:
			// Set the stop state and broadcast to all waiters,
			// because Run waits on cond.Wait.
			r.runState = registerStateStopping
			r.cond.Broadcast()
			r.cond.Wait() // Wait for the stopped state.

		case registerStateStopping:
			// The monitor is not stopped yet. Wait.
			r.cond.Wait()

		case registerStateStopped:
			// The loop condition stops the loop in this state.
		}
	}
	return nil
}

// serviceID returns the unique ID for this proxy service.
func (r *RegisterMonitor) serviceID() string {
	id := fmt.Sprintf("%s-proxy", r.Service)
	if r.IDSuffix != "" {
		id += "-" + r.IDSuffix
	}

	return id
}

// serviceName returns the non-unique name of this proxy service.
func (r *RegisterMonitor) serviceName() string {
	return fmt.Sprintf("%s-proxy", r.Service)
}

// checkID is the unique ID for the registered health check.
func (r *RegisterMonitor) checkID() string {
	return fmt.Sprintf("%s-ttl", r.serviceID())
}
