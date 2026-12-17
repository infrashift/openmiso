// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/hashicorp/go-metrics"
	"github.com/hashicorp/go-metrics/prometheus"
	"github.com/hashicorp/go-uuid"

	"github.com/infrashift/openmiso/agent/audit"
	"github.com/infrashift/openmiso/agent/structs"
)

// auditCounters gives the definitions of the metrics of the audit log.
func auditCounters() []prometheus.CounterDefinition {
	return []prometheus.CounterDefinition{{
		Name: []string{"audit", "write_failed"},
		Help: "Counts the audit events that the agent could not write to each sink.",
	}}
}

// auditTokenNotFound is the error in an event when the agent cannot find the
// token of the request. It is constant, so the event never has the token.
const auditTokenNotFound = "the agent cannot find the token"

// openAuditLog opens the audit log of the configuration (ADR-0026). The agent
// does not start when it cannot open a sink.
func (a *Agent) openAuditLog() error {
	if len(a.config().AuditSinks) == 0 {
		return nil
	}
	l, err := audit.Open(a.config().AuditSinks)
	if err != nil {
		return fmt.Errorf("failed to open the audit log: %w", err)
	}
	a.auditLog = l
	return nil
}

// closeAuditLog closes the audit log after the HTTP servers stopped.
func (a *Agent) closeAuditLog() {
	if a.auditLog == nil {
		return
	}
	if err := a.auditLog.Close(); err != nil {
		a.logger.Error("failed to close the audit log", "error", err)
	}
}

// withAudit writes an event before and after each request. It is outside the
// handler that selects the endpoint, so it also records a request for an
// unknown path.
func (s *HTTPHandlers) withAudit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		auth, details := s.auditAuth(req), s.auditRequest(req)
		s.writeAuditEvent(audit.OperationStart, auth, details, nil)

		recorder := &statusRecorder{ResponseWriter: resp}
		finished := false
		defer func() {
			status := recorder.statusCode()
			if !finished && recorder.status == 0 {
				// The handler panicked before it sent a status.
				status = http.StatusInternalServerError
			}
			s.writeAuditEvent(audit.OperationComplete, auth, details, &audit.Response{Status: strconv.Itoa(status)})
		}()
		next.ServeHTTP(recorder, req)
		finished = true
	})
}

// auditAuth identifies the token that the request uses. A request without a
// token uses the default token of the agent or the anonymous token.
func (s *HTTPHandlers) auditAuth(req *http.Request) audit.Auth {
	var secret string
	s.parseToken(req, &secret)
	result, err := s.agent.delegate.ResolveTokenAndDefaultMeta(secret, nil, nil)
	if err != nil || result.ACLIdentity == nil {
		return audit.Auth{Error: auditTokenNotFound}
	}
	auth := audit.Auth{AccessorID: result.AccessorID()}
	if t, ok := result.ACLIdentity.(*structs.ACLToken); ok {
		auth.Description = t.Description
		if !t.CreateTime.IsZero() {
			created := t.CreateTime.UTC()
			auth.CreateTime = &created
		}
	}
	return auth
}

// auditRequest gives the data of the request without its secrets.
func (s *HTTPHandlers) auditRequest(req *http.Request) audit.Request {
	query := req.URL.Query()
	return audit.Request{
		ID:         s.auditID(),
		Operation:  req.Method,
		Endpoint:   aclEndpointRE.ReplaceAllString(req.URL.Path, "$1<hidden>$4"),
		Partition:  firstNotEmpty(query.Get("partition"), req.Header.Get("X-Miso-Partition")),
		Namespace:  firstNotEmpty(query.Get("ns"), req.Header.Get("X-Miso-Namespace")),
		RemoteAddr: req.RemoteAddr,
		UserAgent:  req.UserAgent(),
		Host:       req.Host,
	}
}

func firstNotEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// auditID gives a new ID. The event is more important than its ID, so an
// error of the random source gives an empty ID.
func (s *HTTPHandlers) auditID() string {
	id, err := uuid.GenerateUUID()
	if err != nil {
		s.agent.logger.Error("failed to make the ID of an audit event", "error", err)
		return ""
	}
	return id
}

// writeAuditEvent writes one event. The delivery is "best-effort": after an
// error the request continues, and the agent log and a metric show the error.
func (s *HTTPHandlers) writeAuditEvent(stage audit.Stage, auth audit.Auth, req audit.Request, resp *audit.Response) { //nolint:gocritic // hugeParam: the event holds copies of these values.
	event := audit.NewEvent(s.auditID(), time.Now(), stage, auth, req)
	event.Payload.Response = resp
	if err := s.agent.auditLog.Write(&event); err != nil {
		metrics.IncrCounter([]string{"audit", "write_failed"}, 1)
		s.agent.logger.Error("failed to write an audit event", "error", err)
	}
}

// statusRecorder keeps the status of a response.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

// WriteHeader keeps the first final status. A status below 200 is only
// information, and the final status comes later.
func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 && status >= http.StatusOK {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

// Write sends the status 200 when the handler did not send a status.
func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Flush lets the stream endpoints send each line when it occurs.
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap gives the response writer to http.ResponseController.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *statusRecorder) statusCode() int {
	if r.status == 0 {
		return http.StatusOK
	}
	return r.status
}
