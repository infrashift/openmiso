// SPDX-License-Identifier: MPL-2.0

package oidcauth

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/square/go-jose.v2"
	"gopkg.in/square/go-jose.v2/jwt"

	"github.com/infrashift/openmiso/logging"
)

// TestJWT_SupportedAlgs checks that the jwt type accepts only the algorithms
// in JWTSupportedAlgs, and that an empty list accepts an EdDSA token.
func TestJWT_SupportedAlgs(t *testing.T) {
	t.Parallel()

	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	der, err := x509.MarshalPKIXPublicKey(pub)
	require.NoError(t, err)
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	keySet, err := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
		{Key: pub, KeyID: "key1", Algorithm: oidc.EdDSA, Use: "sig"},
	}})
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, writeErr := w.Write(keySet)
		assert.NoError(t, writeErr)
	}))
	t.Cleanup(srv.Close)

	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.EdDSA, Key: jose.JSONWebKey{Key: priv, KeyID: "key1"}}, nil)
	require.NoError(t, err)
	now := time.Now()
	token, err := jwt.Signed(signer).Claims(jwt.Claims{
		Audience: jwt.Audience{"openmiso"},
		IssuedAt: jwt.NewNumericDate(now),
		Expiry:   jwt.NewNumericDate(now.Add(time.Hour)),
	}).CompactSerialize()
	require.NoError(t, err)

	sources := map[string]Config{
		"jwks":        {JWKSURL: srv.URL},
		"static keys": {JWTValidationPubKeys: []string{pubPEM}},
	}
	cases := map[string]struct {
		algs      []string
		expectErr string
	}{
		"empty list":    {},
		"in the list":   {algs: []string{oidc.RS256, oidc.EdDSA}},
		"not in a list": {algs: []string{oidc.RS256}, expectErr: `the algorithm "EdDSA" is not in JWTSupportedAlgs`},
	}
	for sourceName, source := range sources {
		for name, tc := range cases {
			t.Run(sourceName+"/"+name, func(t *testing.T) {
				config := source
				config.Type = TypeJWT
				config.BoundAudiences = []string{"openmiso"}
				config.JWTSupportedAlgs = tc.algs

				oa, err := New(&config, logging.NewDiscard())
				require.NoError(t, err)
				t.Cleanup(oa.Stop)

				_, err = oa.ClaimsFromJWT(t.Context(), token)
				if tc.expectErr != "" {
					require.ErrorContains(t, err, tc.expectErr)
					return
				}
				require.NoError(t, err)
			})
		}
	}
}
