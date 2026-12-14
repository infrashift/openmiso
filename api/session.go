// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"errors"
	"fmt"
	"net/http"
	"time"
)

const (
	// SessionBehaviorRelease is the default behavior. When the session
	// becomes invalid, the server releases all the locks of the session.
	SessionBehaviorRelease = "release"

	// SessionBehaviorDelete tells the server to delete all the locks of the
	// session when the session becomes invalid. It is similar to the
	// ephemeral nodes of ZooKeeper.
	SessionBehaviorDelete = "delete"
)

// ErrSessionExpired is the error of RenewPeriodic when the session is gone.
var ErrSessionExpired = errors.New("session expired") // semscope: allow(NASA-P10-06) an exported sentinel error.

// SessionEntry is a session.
type SessionEntry struct {
	CreateIndex uint64
	ID          string
	Name        string
	Node        string
	LockDelay   time.Duration
	Behavior    string
	TTL         string
	Namespace   string `json:",omitempty"`

	// Checks is an old field. Use NodeChecks and ServiceChecks.
	Checks []string

	// NodeChecks and ServiceChecks are the checks of the session. A service
	// check can have a namespace.
	NodeChecks    []string
	ServiceChecks []ServiceCheck
}

// ServiceCheck is a service check of a session.
type ServiceCheck struct {
	ID        string
	Namespace string
}

// Session gives access to the session endpoints.
type Session struct {
	c *Client
}

// Session returns a handle to the session endpoints.
func (c *Client) Session() *Session {
	return &Session{c}
}

// CreateNoChecks is like Create, but the session has no health checks.
func (s *Session) CreateNoChecks(se *SessionEntry, q *WriteOptions) (string, *WriteMeta, error) {
	body := make(map[string]interface{})
	body["NodeChecks"] = []string{}
	if se != nil {
		addSessionFields(body, se)
	}
	return s.create(body, q)
}

// Create makes a new session. A session entry sets the fields of the
// session. If se is nil, the session has the default values.
func (s *Session) Create(se *SessionEntry, q *WriteOptions) (string, *WriteMeta, error) {
	if se == nil {
		return s.create(nil, q)
	}
	body := make(map[string]interface{})
	addSessionFields(body, se)
	if len(se.Checks) > 0 {
		body["Checks"] = se.Checks
	}
	if len(se.NodeChecks) > 0 {
		body["NodeChecks"] = se.NodeChecks
	}
	if len(se.ServiceChecks) > 0 {
		body["ServiceChecks"] = se.ServiceChecks
	}
	return s.create(body, q)
}

// addSessionFields adds the fields of se that have a value, other than the
// checks, to body.
func addSessionFields(body map[string]interface{}, se *SessionEntry) {
	if se.Name != "" {
		body["Name"] = se.Name
	}
	if se.Node != "" {
		body["Node"] = se.Node
	}
	if se.LockDelay != 0 {
		body["LockDelay"] = durToMsec(se.LockDelay)
	}
	if se.Behavior != "" {
		body["Behavior"] = se.Behavior
	}
	if se.TTL != "" {
		body["TTL"] = se.TTL
	}
}

func (s *Session) create(obj interface{}, q *WriteOptions) (string, *WriteMeta, error) {
	var out struct{ ID string }
	wm, err := s.c.write("/v1/session/create", obj, &out, q)
	if err != nil {
		return "", nil, err
	}
	return out.ID, wm, nil
}

// Destroy makes the session id invalid.
func (s *Session) Destroy(id string, q *WriteOptions) (*WriteMeta, error) {
	wm, err := s.c.write("/v1/session/destroy/"+id, nil, nil, q)
	if err != nil {
		return nil, err
	}
	return wm, nil
}

// Renew renews the TTL of the session id.
func (s *Session) Renew(id string, q *WriteOptions) (*SessionEntry, *WriteMeta, error) {
	r := s.c.newRequest(http.MethodPut, "/v1/session/renew/"+id)
	r.setWriteOptions(q)
	rtt, resp, err := s.c.doRequest(r)
	if err != nil {
		return nil, nil, err
	}
	defer closeResponseBody(resp)

	wm := &WriteMeta{RequestTime: rtt}

	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, wm, nil
	case http.StatusOK:
	default:
		return nil, nil, fmt.Errorf("Unexpected response code: %d", resp.StatusCode) //nolint:staticcheck // ST1005: the public API keeps the Consul error text (ADR-0023).
	}

	var entries []*SessionEntry
	if err := decodeBody(resp, &entries); err != nil {
		return nil, nil, fmt.Errorf("Failed to read response: %w", err) //nolint:staticcheck // ST1005: the public API keeps the Consul error text (ADR-0023).
	}
	if len(entries) > 0 {
		return entries[0], wm, nil
	}
	return nil, wm, nil
}

// renewSession renews the session of a lock or a semaphore until doneCh
// closes. The monitor of the lock finds a lost session, so the caller does not
// need the error of the renewal.
func renewSession(s *Session, ttl, id string, q *WriteOptions, doneCh <-chan struct{}) {
	_ = s.RenewPeriodic(ttl, id, q, doneCh) //nolint:errcheck // the lock monitor finds a lost session. semscope: allow(NASA-P10-07) the same reason.
}

// RenewPeriodic calls Session.Renew on the session id until doneCh closes.
// Run it in a goroutine that keeps the session valid.
func (s *Session) RenewPeriodic(initialTTL, id string, q *WriteOptions, doneCh <-chan struct{}) error {
	ctx := q.Context()

	ttl, err := time.ParseDuration(initialTTL)
	if err != nil {
		return err
	}

	waitDur := ttl / 2
	lastRenewTime := time.Now()
	var lastErr error
	// semscope: allow(NASA-P10-02) the loop runs until doneCh closes, the context ends or the session expires.
	for {
		if time.Since(lastRenewTime) > ttl {
			return lastErr
		}
		select {
		case <-time.After(waitDur):
			entry, _, err := s.Renew(id, q)
			if err != nil {
				waitDur = time.Second
				lastErr = err
				continue
			}
			if entry == nil {
				return ErrSessionExpired
			}

			ttl = renewedTTL(entry.TTL, ttl)
			waitDur = ttl / 2
			lastRenewTime = time.Now()

		case <-doneCh:
			// Destroy the session. The renewal ends in all cases, so a failed
			// destroy only lets the session expire at the end of its TTL.
			_, err := s.Destroy(id, q)
			return err

		case <-ctx.Done():
			// Stop now. A destroy uses the canceled context of q, so it
			// fails at once.
			return ctx.Err()
		}
	}
}

// renewedTTL returns the TTL that the server sent after a renewal. The server
// can change the TTL. If the TTL does not parse or is not positive, the
// function returns old. A TTL of 0 stops the renewal.
func renewedTTL(sent string, old time.Duration) time.Duration {
	ttl, err := time.ParseDuration(sent)
	if err != nil || ttl <= 0 {
		return old
	}
	return ttl
}

// Info looks up the session id.
func (s *Session) Info(id string, q *QueryOptions) (*SessionEntry, *QueryMeta, error) {
	var entries []*SessionEntry
	qm, err := s.c.query("/v1/session/info/"+id, &entries, q)
	if err != nil {
		return nil, nil, err
	}
	if len(entries) > 0 {
		return entries[0], qm, nil
	}
	return nil, qm, nil
}

// Node gets the sessions of a node.
func (s *Session) Node(node string, q *QueryOptions) ([]*SessionEntry, *QueryMeta, error) {
	var entries []*SessionEntry
	qm, err := s.c.query("/v1/session/node/"+node, &entries, q)
	if err != nil {
		return nil, nil, err
	}
	return entries, qm, nil
}

// List gets all the active sessions.
func (s *Session) List(q *QueryOptions) ([]*SessionEntry, *QueryMeta, error) {
	var entries []*SessionEntry
	qm, err := s.c.query("/v1/session/list", &entries, q)
	if err != nil {
		return nil, nil, err
	}
	return entries, qm, nil
}
