// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type mockAPI struct {
	ts *httptest.Server
	t  *testing.T
	mock.Mock
}

func setupMockAPI(t *testing.T) (*mockAPI, *Client) {
	mapi := mockAPI{t: t}
	mapi.Test(t)
	mapi.ts = httptest.NewServer(&mapi)
	t.Cleanup(func() {
		mapi.ts.Close()
		mapi.AssertExpectations(t)
	})

	cfg := DefaultConfig()
	cfg.Address = mapi.ts.URL

	client, err := NewClient(cfg)
	require.NoError(t, err)
	return &mapi, client
}

// ServeHTTP records the call with the method, the path and the body of r,
// and sends the reply that the test set for the call.
func (m *mockAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ret := m.Called(r.Method, r.URL.Path, requestBody(r))

	if replyFn, ok := ret.Get(0).(func(http.ResponseWriter, *http.Request)); ok {
		replyFn(w, r)
		return
	}
}

// requestBody returns the body of r for a match with the expected body. A
// JSON object gives a map. Other body data gives the raw bytes. An empty body
// gives nil.
func requestBody(r *http.Request) interface{} {
	if r.Body == nil {
		return nil
	}
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil || len(bodyBytes) == 0 {
		return nil
	}

	var bodyMap map[string]interface{}
	if err = json.Unmarshal(bodyBytes, &bodyMap); err == nil {
		return bodyMap
	}
	return bodyBytes
}

func (m *mockAPI) static(method, path string, body interface{}) *mock.Call {
	return m.On("ServeHTTP", method, path, body)
}

func (m *mockAPI) withReply(method, path string, body interface{}, status int, reply interface{}) *mock.Call {
	return m.static(method, path, body).Return(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)

		if reply == nil {
			return
		}

		// The handler does not run in the test goroutine, so it uses assert
		// and not require.
		rdr, ok := reply.(io.Reader)
		if ok {
			_, err := io.Copy(w, rdr)
			assert.NoError(m.t, err)
			return
		}

		enc := json.NewEncoder(w)
		assert.NoError(m.t, enc.Encode(reply))
	})
}
