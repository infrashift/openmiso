// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"bytes"
	"net/http"
	"strconv"
)

// uuidLength is the length of a UUID in its text form, with the four dashes.
const uuidLength = 36

// Event gives access to the event endpoints.
type Event struct {
	c *Client
}

// UserEvent is an event that a user sent.
type UserEvent struct {
	ID            string
	Name          string
	Payload       []byte
	NodeFilter    string
	ServiceFilter string
	TagFilter     string
	Version       int
	LTime         uint64
}

// Event returns a handle to the event endpoints.
func (c *Client) Event() *Event {
	return &Event{c}
}

// Fire sends a new user event. The agent uses only the name, the payload and
// the filters of params. Fire returns the ID of the event or an error. The
// request can go to a different datacenter.
func (e *Event) Fire(params *UserEvent, q *WriteOptions) (string, *WriteMeta, error) {
	r := e.c.newRequest(http.MethodPut, "/v1/event/fire/"+params.Name)
	r.setWriteOptions(q)
	if params.NodeFilter != "" {
		r.params.Set("node", params.NodeFilter)
	}
	if params.ServiceFilter != "" {
		r.params.Set("service", params.ServiceFilter)
	}
	if params.TagFilter != "" {
		r.params.Set("tag", params.TagFilter)
	}
	if params.Payload != nil {
		r.body = bytes.NewReader(params.Payload)
	}
	r.header.Set("Content-Type", "application/octet-stream")

	rtt, resp, err := e.c.doRequestContext(q.Context(), r)
	if err != nil {
		return "", nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return "", nil, err
	}

	wm := &WriteMeta{RequestTime: rtt}
	var out UserEvent
	if err := decodeBody(resp, &out); err != nil {
		return "", nil, err
	}
	return out.ID, wm, nil
}

// List returns the most recent events that the agent received. If name is
// not empty, List returns only the events with that name. The endpoint
// accepts a type of `blocking` query. The index does not always increase, and
// the response does not give `LastContact` or `KnownLeader`.
func (e *Event) List(name string, q *QueryOptions) ([]*UserEvent, *QueryMeta, error) {
	var params map[string]string
	if name != "" {
		params = map[string]string{"name": name}
	}
	return queryValue[[]*UserEvent](q.Context(), e.c, "/v1/event/list", params, q)
}

// IDToIndex converts the event ID `uuid` into a `WaitIndex`. It calculates
// the index in the same way as the agent. If `uuid` is not a UUID in its text
// form, IDToIndex returns 0.
func (e *Event) IDToIndex(uuid string) uint64 {
	if len(uuid) != uuidLength {
		return 0
	}
	lower := uuid[0:8] + uuid[9:13] + uuid[14:18]
	upper := uuid[19:23] + uuid[24:36]
	lowVal, err := strconv.ParseUint(lower, 16, 64)
	if err != nil {
		return 0
	}
	highVal, err := strconv.ParseUint(upper, 16, 64)
	if err != nil {
		return 0
	}
	return lowVal ^ highVal
}
