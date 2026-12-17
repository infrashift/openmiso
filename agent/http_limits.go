// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"errors"
	"math"
	"net/http"

	"github.com/infrashift/openmiso/lib/assert"
)

// minRequestBodyLimit is the smallest limit for the body of an HTTP request:
// 512 KiB. The kv_max_value_size and txn_max_req_len settings can make the
// limit larger.
const minRequestBodyLimit int64 = 512 * 1024

// unlimitedBodyPath is the one endpoint that accepts a body of any size. A
// snapshot restore sends the full state of the cluster.
const unlimitedBodyPath = "/v1/snapshot"

// defaultContentType is the media type of a response when the handler does
// not set one. Without it, net/http examines the body to find a type. A body
// that contains HTML then gets the type text/html (CVE-2024-10086).
const defaultContentType = "text/plain; charset=utf-8"

// requestBodyLimit returns the maximum size of an HTTP request body. The
// limit is the largest of minRequestBodyLimit, kv_max_value_size and
// txn_max_req_len. So each valid KV request and each valid txn request fits.
func (s *HTTPHandlers) requestBodyLimit() int64 {
	limit := minRequestBodyLimit
	if kv := clampToInt64(s.agent.config().KVMaxValueSize); kv > limit {
		limit = kv
	}
	if txn := clampToInt64(s.agent.config().TxnMaxReqLen); txn > limit {
		limit = txn
	}
	assert.That(limit >= minRequestBodyLimit, "the body limit must not be below the minimum")
	return limit
}

// clampToInt64 converts a size from the configuration to int64. A size above
// math.MaxInt64 becomes math.MaxInt64.
func clampToInt64(size uint64) int64 {
	if size > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(size)
}

// bodyLimiter gives the maximum size of a request body. HTTPHandlers reads
// the limit from the configuration for each request, so a reload changes it.
type bodyLimiter interface {
	requestBodyLimit() int64
}

// withRequestLimits sets the default response headers and limits the size of
// the request body before the next handler reads it.
//
// The handlers read and decode the body before they check the ACL token. A
// client with no token can send a large body to use all the memory of the
// agent. The limit stops this (CVE-2025-11374, CVE-2025-11375, CVE-2026-19113,
// CVE-2026-105626).
func withRequestLimits(next http.Handler, limiter bodyLimiter) http.Handler {
	assert.That(next != nil, "the next handler must be set")
	assert.That(limiter != nil, "the body limiter must be set")
	return http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		header := resp.Header()
		header.Set("Content-Type", defaultContentType)
		header.Set("X-Content-Type-Options", "nosniff")
		if req.Body != nil && req.URL.Path != unlimitedBodyPath {
			req.Body = http.MaxBytesReader(resp, req.Body, limiter.requestBodyLimit())
		}
		next.ServeHTTP(resp, req)
	})
}

// isRequestTooLarge returns true when err comes from a body that is larger
// than the limit of withRequestLimits.
func isRequestTooLarge(err error) bool {
	var tooLarge *http.MaxBytesError
	return errors.As(err, &tooLarge)
}
