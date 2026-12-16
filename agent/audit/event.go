// SPDX-License-Identifier: MPL-2.0

// Package audit writes one JSON line for each audit event of the HTTP API
// (ADR-0026).
package audit

import "time"

// Stage tells if the agent starts or completes a request.
type Stage string

const (
	// OperationStart is the stage before the agent handles the request.
	OperationStart Stage = "OperationStart"
	// OperationComplete is the stage after the agent handled the request.
	OperationComplete Stage = "OperationComplete"
)

const (
	eventType      = "audit"
	payloadVersion = "1"
	payloadType    = "HTTPEvent"
)

// Event is one line of the audit log.
type Event struct {
	CreatedAt time.Time `json:"created_at"`
	EventType string    `json:"event_type"`
	Payload   Payload   `json:"payload"`
}

// Payload is the body of an event.
type Payload struct {
	// ID identifies the event. The two events of a request have different IDs.
	ID        string    `json:"id"`
	Version   string    `json:"version"`
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Auth      Auth      `json:"auth"`
	Request   Request   `json:"request"`
	// Response is nil in the stage OperationStart.
	Response *Response `json:"response,omitempty"`
	Stage    Stage     `json:"stage"`
}

// Auth identifies the ACL token of a request. It never has the secret ID.
type Auth struct {
	AccessorID  string     `json:"accessor_id"`
	Description string     `json:"description,omitempty"`
	CreateTime  *time.Time `json:"create_time,omitempty"`
	// Error tells that the agent did not find the token.
	Error string `json:"error,omitempty"`
}

// Request has the data of the HTTP request. It has no query string and no
// body, because these can have secrets.
type Request struct {
	// ID is the same in the two events of a request.
	ID         string `json:"id"`
	Operation  string `json:"operation"`
	Endpoint   string `json:"endpoint"`
	Partition  string `json:"partition,omitempty"`
	Namespace  string `json:"namespace,omitempty"`
	RemoteAddr string `json:"remote_addr"`
	UserAgent  string `json:"user_agent"`
	Host       string `json:"host"`
}

// Response has the HTTP status of the response.
type Response struct {
	Status string `json:"status"`
}

// NewEvent gives an event with the constant fields of an HTTP event. The
// payload time is the time of the stage.
func NewEvent(id string, now time.Time, stage Stage, auth Auth, req Request) Event { //nolint:gocritic // hugeParam: the event holds copies of these values.
	now = now.UTC()
	return Event{
		CreatedAt: now,
		EventType: eventType,
		Payload: Payload{
			ID: id, Version: payloadVersion, Type: payloadType, Timestamp: now,
			Auth: auth, Request: req, Stage: stage,
		},
	}
}
