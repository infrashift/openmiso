// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openbao/openbao/api/v2"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

func TestGCPAuth_Validate(t *testing.T) {
	cases := map[string]struct {
		params map[string]any
		expErr string
	}{
		"iam":                   {params: map[string]any{"role": "r", "service_account_email": "sa@p.iam.gserviceaccount.com"}},
		"gce":                   {params: map[string]any{"role": "r", "type": "gce"}},
		"no role":               {params: map[string]any{"type": "gce"}, expErr: `"role" is necessary`},
		"iam without account":   {params: map[string]any{"role": "r", "type": "iam"}, expErr: `"service_account_email" is necessary`},
		"unknown type":          {params: map[string]any{"role": "r", "type": "gke"}, expErr: `must be "iam" or "gce", not "gke"`},
		"param is not a string": {params: map[string]any{"role": 1}, expErr: "invalid type for field role"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := NewGCPAuthClient(&structs.VaultAuthMethod{Type: "gcp", Params: c.params})
			if c.expErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, c.expErr)
		})
	}
}

// fakeGCP is a gcpCloud for the tests.
type fakeGCP struct {
	signErr error
}

func (f fakeGCP) signJWT(_ context.Context, serviceAccount, payload string) (string, error) {
	if f.signErr != nil {
		return "", f.signErr
	}
	return "signed:" + serviceAccount + ":" + payload, nil
}

func (fakeGCP) metadata(_ context.Context, path string) (string, error) {
	return "metadata:" + path, nil
}

// newTestGCPAuth returns a gcpAuth with fake GCP calls.
func newTestGCPAuth(t *testing.T, params map[string]any) *gcpAuth {
	t.Helper()
	authIF, err := NewGCPAuthClient(&structs.VaultAuthMethod{Type: "gcp", MountPath: "gcp-test", Params: params})
	require.NoError(t, err)
	auth, ok := authIF.(*gcpAuth)
	require.True(t, ok)
	auth.cloud = fakeGCP{}
	return auth
}

func TestGCPAuth_JWT(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_000_000, 0)

	t.Run("iam", func(t *testing.T) {
		auth := newTestGCPAuth(t, map[string]any{"role": "my-role", "service_account_email": "sa@p.iam.gserviceaccount.com"})
		jwt, err := auth.jwt(ctx, now)
		require.NoError(t, err)
		require.Equal(t,
			`signed:sa@p.iam.gserviceaccount.com:{"aud":"vault/my-role","exp":1000600,"sub":"sa@p.iam.gserviceaccount.com"}`,
			jwt)
	})

	t.Run("gce", func(t *testing.T) {
		auth := newTestGCPAuth(t, map[string]any{"role": "my-role", "type": "gce"})
		jwt, err := auth.jwt(ctx, now)
		require.NoError(t, err)
		require.Equal(t,
			"metadata:instance/service-accounts/default/identity?audience=http%3A%2F%2Fvault%2Fmy-role&format=full",
			jwt)
	})

	t.Run("signer error", func(t *testing.T) {
		auth := newTestGCPAuth(t, map[string]any{"role": "my-role", "service_account_email": "sa@p.iam.gserviceaccount.com"})
		auth.cloud = fakeGCP{signErr: errors.New("denied")}
		_, err := auth.jwt(ctx, now)
		require.ErrorContains(t, err, "could not sign the JWT for sa@p.iam.gserviceaccount.com: denied")
	})
}

func TestGCPAuth_Login(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`{"auth":{"client_token":"test-token"}}`))
		if err != nil {
			t.Errorf("write the response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)

	client, err := api.NewClient(&api.Config{Address: srv.URL})
	require.NoError(t, err)

	auth := newTestGCPAuth(t, map[string]any{"role": "my-role", "type": "gce"})
	secret, err := auth.Login(context.Background(), client)
	require.NoError(t, err)
	require.Equal(t, "test-token", secret.Auth.ClientToken)
	require.Equal(t, "/v1/auth/gcp-test/login", gotPath)
	require.Equal(t, "my-role", gotBody["role"])
	require.Contains(t, gotBody["jwt"], "metadata:instance/service-accounts/default/identity")
}
