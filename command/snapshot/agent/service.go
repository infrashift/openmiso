// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/hashicorp/go-uuid"

	"github.com/infrashift/openmiso/api"
)

const (
	aliveCheckName  = "OpenMiso Snapshot Agent Alive"
	savingCheckName = "OpenMiso Snapshot Agent Saving Snapshots"

	// checkTTL is the time after which a check without an update is critical.
	checkTTL = 30 * time.Second
)

// catalogService keeps the snapshot agent in the catalog. Each agent has the
// first check. Only the holder of the lock has the second check.
type catalogService struct {
	client          *api.Client
	logger          *slog.Logger
	id              string
	name            string
	deregisterAfter time.Duration

	// changed tells the loop to update the checks at once.
	changed chan struct{}

	mu      sync.Mutex
	holder  bool
	lastErr error
	output  string
}

func newCatalogService(client *api.Client, logger *slog.Logger, cfg snapshotSettings) (*catalogService, error) {
	id, err := uuid.GenerateUUID()
	if err != nil {
		return nil, fmt.Errorf("make the ID of the service: %w", err)
	}
	return &catalogService{
		client: client, logger: logger, id: cfg.Service + "-" + id, name: cfg.Service,
		deregisterAfter: cfg.DeregisterAfter, changed: make(chan struct{}, 1),
	}, nil
}

// setHolder records if this agent holds the lock.
func (s *catalogService) setHolder(holder bool) {
	s.mu.Lock()
	s.holder, s.lastErr, s.output = holder, nil, "The agent holds the lock."
	s.mu.Unlock()
	s.wake()
}

// setResult records the result of the last snapshot.
func (s *catalogService) setResult(output string, err error) {
	s.mu.Lock()
	s.lastErr, s.output = err, output
	s.mu.Unlock()
	s.wake()
}

// wake tells the loop that the state changed.
func (s *catalogService) wake() {
	select {
	case s.changed <- struct{}{}:
	default: // The loop has an update to do, and it reads the new state.
	}
}

// snapshotState gives the status and the output of the check of the snapshots.
// The status is empty if this agent does not hold the lock.
func (s *catalogService) snapshotState() (status, output string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case !s.holder:
		return "", ""
	case s.lastErr != nil:
		return api.HealthCritical, s.lastErr.Error()
	default:
		return api.HealthPassing, s.output
	}
}

// run updates the checks until ctx ends. Then it removes the service.
func (s *catalogService) run(ctx context.Context) {
	ticker := time.NewTicker(checkTTL / 3)
	defer ticker.Stop()
	registered := false
	for ctx.Err() == nil {
		err := s.update() //nolint:contextcheck // the client has a short timeout.
		if err != nil {
			s.logger.Error("Failed to update the service in the catalog", "service", s.name, "error", err)
		}
		registered = registered || err == nil
		select {
		case <-ctx.Done():
		case <-ticker.C:
		case <-s.changed:
		}
	}
	if !registered {
		return
	}
	if err := s.client.Agent().ServiceDeregister(s.id); err != nil { //nolint:contextcheck // the request occurs after the end of the context.
		s.logger.Error("Failed to remove the service from the catalog", "service", s.name, "error", err)
	}
}

// update sends the state of each check. If the local agent does not know a
// check, update registers it. So the service comes back after a data loss.
func (s *catalogService) update() error {
	agent := s.client.Agent()
	aliveID, savingID := s.id+":alive", s.id+":saving"
	if err := agent.UpdateTTL(aliveID, "", api.HealthPassing); err != nil {
		if err := s.register(aliveID); err != nil {
			return err
		}
	}
	status, output := s.snapshotState()
	if status == "" {
		return s.removeCheck(savingID)
	}
	if err := agent.UpdateTTL(savingID, output, status); err == nil {
		return nil
	}
	return agent.CheckRegister(&api.AgentCheckRegistration{
		ID: savingID, Name: savingCheckName, ServiceID: s.id,
		AgentServiceCheck: api.AgentServiceCheck{TTL: checkTTL.String(), Status: status},
	})
}

func (s *catalogService) register(aliveID string) error {
	check := &api.AgentServiceCheck{
		CheckID: aliveID, Name: aliveCheckName, TTL: checkTTL.String(), Status: api.HealthPassing,
	}
	if s.deregisterAfter > 0 {
		check.DeregisterCriticalServiceAfter = s.deregisterAfter.String()
	}
	service := &api.AgentServiceRegistration{
		ID: s.id, Name: s.name, Meta: map[string]string{"pid": fmt.Sprint(os.Getpid())},
		Checks: api.AgentServiceChecks{check},
	}
	return s.client.Agent().ServiceRegister(service)
}

// removeCheck removes the check id if the local agent has it.
func (s *catalogService) removeCheck(id string) error {
	checks, err := s.client.Agent().ChecksWithFilter(fmt.Sprintf("CheckID == %q", id))
	if err != nil || len(checks) == 0 {
		return err
	}
	return s.client.Agent().CheckDeregister(id)
}
