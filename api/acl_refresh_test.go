// SPDX-License-Identifier: MPL-2.0

package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestAPI_ACLRefresh checks ACL.Refresh with a real agent and a jwt auth
// method. A new JWT gives the login token a new expiration time. The token
// keeps its secret. A JWT of another service gets a 403.
func TestAPI_ACLRefresh(t *testing.T) {
	t.Parallel()
	c, s := makeACLClient(t)
	s.WaitForSerfCheck(t)

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	pubKey := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	_, _, err = c.ACL().AuthMethodCreate(&ACLAuthMethod{
		Name:        "jwt-refresh",
		Type:        "jwt",
		MaxTokenTTL: time.Hour,
		Config: map[string]interface{}{
			"JWTValidationPubKeys": []string{pubKey},
			"JWTSupportedAlgs":     []string{"ES256"},
			"BoundAudiences":       []string{"openmiso"},
			"ClaimMappings":        map[string]string{"service": "service"},
		},
	}, nil)
	require.NoError(t, err)
	_, _, err = c.ACL().BindingRuleCreate(&ACLBindingRule{
		AuthMethod: "jwt-refresh",
		BindType:   BindingRuleBindTypeService,
		BindName:   "${value.service}",
	}, nil)
	require.NoError(t, err)

	// A client without a token: login and refresh do not need one.
	conf := c.config
	conf.Token = ""
	anon, err := NewClient(&conf)
	require.NoError(t, err)

	login, _, err := anon.ACL().Login(&ACLLoginParams{AuthMethod: "jwt-refresh", BearerToken: signES256(t, key, "web")}, nil)
	require.NoError(t, err)
	require.NotNil(t, login.ExpirationTime)

	time.Sleep(20 * time.Millisecond)
	opts := &WriteOptions{Token: login.SecretID}
	out, _, err := anon.ACL().Refresh(&ACLLoginParams{AuthMethod: "jwt-refresh", BearerToken: signES256(t, key, "web")}, opts)
	require.NoError(t, err)
	require.Equal(t, login.AccessorID, out.AccessorID)
	require.Equal(t, login.SecretID, out.SecretID)
	require.True(t, out.ExpirationTime.After(*login.ExpirationTime))
	require.InDelta(t, float64(time.Hour), float64(out.ExpirationTTL), float64(time.Second))

	read, _, err := c.ACL().TokenRead(login.AccessorID, nil)
	require.NoError(t, err)
	require.True(t, read.ExpirationTime.Equal(*out.ExpirationTime))

	_, _, err = anon.ACL().Refresh(&ACLLoginParams{AuthMethod: "jwt-refresh", BearerToken: signES256(t, key, "db")}, opts)
	requireForbidden(t, err)
}

// signES256 gives a JWT with the claims aud (openmiso) and service,
// signed with the key.
func signES256(t *testing.T, key *ecdsa.PrivateKey, service string) string {
	t.Helper()
	now := time.Now().Unix()
	header, err := json.Marshal(map[string]string{"alg": "ES256", "typ": "JWT"})
	require.NoError(t, err)
	claims, err := json.Marshal(map[string]interface{}{
		"aud": "openmiso", "sub": "web-task", "service": service,
		"iat": now, "nbf": now - 5, "exp": now + 60,
	})
	require.NoError(t, err)
	enc := base64.RawURLEncoding
	unsigned := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	digest := sha256.Sum256([]byte(unsigned))
	r, sig, err := ecdsa.Sign(rand.Reader, key, digest[:])
	require.NoError(t, err)
	raw := make([]byte, 64)
	r.FillBytes(raw[:32])
	sig.FillBytes(raw[32:])
	return unsigned + "." + enc.EncodeToString(raw)
}
