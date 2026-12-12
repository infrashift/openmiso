// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package oidcauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckJWKSURL(t *testing.T) {
	t.Parallel()

	const goodKeys = `{"keys":[{"kty":"EC","crv":"P-256",` +
		`"x":"f83OJ3D2xF1Bg8vub9tLe1gHMzV76e8Tus9uPHvRVEU",` +
		`"y":"x_FEzRu9m36HLN_tue659LNpXW6pCyStikYjKIWI5a0"}]}`

	cases := map[string]struct {
		status    int
		body      string
		expectErr string
	}{
		"good key set":  {status: http.StatusOK, body: goodKeys},
		"empty key set": {status: http.StatusOK, body: `{"keys":[]}`, expectErr: "the key set has no keys"},
		"not json":      {status: http.StatusOK, body: "It's not a keyset!", expectErr: "failed to decode keys"},
		"server error":  {status: http.StatusInternalServerError, body: goodKeys, expectErr: "get keys failed"},
		"too large":     {status: http.StatusOK, body: `{"keys":[` + strings.Repeat(" ", maxJWKSBytes) + `]}`, expectErr: "failed to decode keys"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, err := w.Write([]byte(tc.body))
				if err != nil {
					t.Log(err)
				}
			}))
			t.Cleanup(srv.Close)

			err := checkJWKSURL(context.Background(), srv.Client(), srv.URL)
			if tc.expectErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.expectErr)
		})
	}
}
