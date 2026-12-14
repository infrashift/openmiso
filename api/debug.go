// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

// Debug gives access to the `/debug/pprof` endpoints of the target agent.
// These endpoints send profile data.
//
// The agent must set `enable_debug` to true. If not, the agent does not make
// the profile data and these endpoints do not operate.
type Debug struct {
	c *Client
}

// Debug returns a handle that exposes the internal debug endpoints.
func (c *Client) Debug() *Debug {
	return &Debug{c}
}

// Heap returns a pprof heap dump.
func (d *Debug) Heap() ([]byte, error) {
	return d.raw(context.Background(), "/debug/pprof/heap", nil)
}

// Profile returns a pprof CPU profile for the given number of seconds.
func (d *Debug) Profile(seconds int) ([]byte, error) {
	return d.raw(context.Background(), "/debug/pprof/profile", secondsParam(seconds))
}

// PProf returns a pprof profile for the given number of seconds. The caller
// must close the returned `io.ReadCloser` after it reads all the bytes.
func (d *Debug) PProf(ctx context.Context, name string, seconds int) (io.ReadCloser, error) {
	r := d.c.newRequest(http.MethodGet, "/debug/pprof/"+name)
	r.params.Set("seconds", strconv.Itoa(seconds))

	_, resp, err := d.c.doRequestContext(ctx, r)
	if err != nil {
		return nil, fmt.Errorf("error making request: %w", err)
	}
	if err := requireOK(resp); err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Trace returns a trace of the program for the given number of seconds.
func (d *Debug) Trace(seconds int) ([]byte, error) {
	return d.raw(context.Background(), "/debug/pprof/trace", secondsParam(seconds))
}

// Goroutine returns a pprof goroutine profile.
func (d *Debug) Goroutine() ([]byte, error) {
	return d.raw(context.Background(), "/debug/pprof/goroutine", nil)
}

// secondsParam returns the query parameters that set the duration of a
// profile or a trace to the given number of seconds.
func secondsParam(seconds int) map[string]string {
	return map[string]string{"seconds": strconv.Itoa(seconds)}
}

// raw sends a GET request to path with the query parameters params. It
// returns the body of the response as raw bytes. The pprof handlers make the
// body, so raw does not decode it.
func (d *Debug) raw(ctx context.Context, path string, params map[string]string) ([]byte, error) {
	r := d.c.newRequest(http.MethodGet, path)
	for name, value := range params {
		r.params.Set(name, value)
	}

	_, resp, err := d.c.doRequestContext(ctx, r)
	if err != nil {
		return nil, fmt.Errorf("error making request: %w", err)
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}

	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, fmt.Errorf("error decoding body: %w", readErr)
	}
	return body, nil
}
