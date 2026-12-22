// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"
	"time"

	"github.com/hashicorp/consul-net-rpc/net/rpc"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/consul/authmethod/testauth"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/sdk/testutil"
)

// refreshTTL is the MaxTokenTTL of the auth method of the refresh tests.
const refreshTTL = 10 * time.Minute

// TestACLEndpoint_Refresh checks the refresh of a login token (ADR-0036). A
// refresh gives the token a new expiration time, and the token keeps its
// secret. The server refuses a request for a token that it cannot refresh.
func TestACLEndpoint_Refresh(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, srv, codec := testACLServerWithConfig(t, func(c *Config) {
		c.ACLTokenMinExpirationTTL = 10 * time.Millisecond
	}, false)
	waitForLeaderEstablishment(t, srv)
	aclEp := ACL{srv: srv}

	session := testauth.StartSession()
	defer testauth.ResetSession(session)
	testauth.InstallSessionToken(session, "fake-db", "default", "db", "def456")
	testauth.InstallSessionToken(session, "fake-api", "default", "api", "abc123")
	testauth.InstallSessionToken(session, "fake-web", "default", "web", "ghi789")

	method := refreshMethod(t, codec, session, refreshTTL)
	login := refreshLogin(t, &aclEp, method.Name, "fake-db")
	require.NotNil(t, login.ExpirationTime)

	t.Run("new expiration time with the same secret", func(t *testing.T) {
		time.Sleep(20 * time.Millisecond)
		out, err := refreshCall(&aclEp, login.SecretID, method.Name, "fake-db")
		require.NoError(t, err)
		require.Equal(t, login.AccessorID, out.AccessorID)
		require.Equal(t, login.SecretID, out.SecretID)
		require.True(t, out.ExpirationTime.After(*login.ExpirationTime))
		require.Equal(t, login.CreateTime, out.CreateTime)
		require.InDelta(t, float64(refreshTTL), float64(out.ExpirationTTL), float64(time.Second))

		_, stored, err := srv.fsm.State().ACLTokenGetBySecret(nil, login.SecretID, nil)
		require.NoError(t, err)
		require.True(t, stored.ExpirationTime.Equal(*out.ExpirationTime))
		require.Zero(t, stored.ExpirationTTL)
		first, err := srv.fsm.State().ACLTokenMinExpirationTime(true)
		require.NoError(t, err)
		require.True(t, first.Equal(*out.ExpirationTime), "the expires index has the new time")
	})

	t.Run("another identity with other grants", func(t *testing.T) {
		_, err := refreshCall(&aclEp, login.SecretID, method.Name, "fake-api")
		testutil.RequireErrorContains(t, err, "other grants")
	})

	t.Run("an identity without grants", func(t *testing.T) {
		_, err := refreshCall(&aclEp, login.SecretID, method.Name, "fake-web")
		testutil.RequireErrorContains(t, err, "Permission denied")
	})

	t.Run("a bearer token that the method refuses", func(t *testing.T) {
		_, err := refreshCall(&aclEp, login.SecretID, method.Name, "invalid")
		require.Error(t, err)
	})

	t.Run("a token that no login made", func(t *testing.T) {
		_, err := refreshCall(&aclEp, TestDefaultInitialManagementToken, method.Name, "fake-db")
		testutil.RequireErrorContains(t, err, "did not make the token")
	})

	t.Run("a token of another auth method", func(t *testing.T) {
		other := refreshMethod(t, codec, session, refreshTTL)
		_, err := refreshCall(&aclEp, login.SecretID, other.Name, "fake-db")
		testutil.RequireErrorContains(t, err, "did not make the token")
	})

	t.Run("a token that does not exist", func(t *testing.T) {
		_, err := refreshCall(&aclEp, "9d2b4e66-33a5-4c33-9c56-28ebdf0b1c7e", method.Name, "fake-db")
		testutil.RequireErrorContains(t, err, "ACL not found")
	})

	t.Run("no token", func(t *testing.T) {
		_, err := refreshCall(&aclEp, "", method.Name, "fake-db")
		testutil.RequireErrorContains(t, err, "no valid token ID provided")
	})

	t.Run("an expired token", func(t *testing.T) {
		short := refreshMethod(t, codec, session, 50*time.Millisecond)
		token := refreshLogin(t, &aclEp, short.Name, "fake-db")
		time.Sleep(100 * time.Millisecond)
		_, err := refreshCall(&aclEp, token.SecretID, short.Name, "fake-db")
		testutil.RequireErrorContains(t, err, "ACL not found")
	})

	t.Run("a token without an expiration time", func(t *testing.T) {
		forever := refreshMethod(t, codec, session, 0)
		token := refreshLogin(t, &aclEp, forever.Name, "fake-db")
		require.Nil(t, token.ExpirationTime)
		out, err := refreshCall(&aclEp, token.SecretID, forever.Name, "fake-db")
		require.NoError(t, err)
		require.Equal(t, token.SecretID, out.SecretID)
		require.Nil(t, out.ExpirationTime)
		require.Zero(t, out.ExpirationTTL)
	})
}

// refreshMethod makes an auth method of the type `testing` with the TTL, and a binding rule
// that gives the identity db the service identity db.
func refreshMethod(t *testing.T, codec rpc.ClientCodec, session string, ttl time.Duration) *structs.ACLAuthMethod {
	t.Helper()
	method, err := upsertTestCustomizedAuthMethod(codec, TestDefaultInitialManagementToken, "dc1", func(m *structs.ACLAuthMethod) {
		m.Config = map[string]interface{}{"SessionID": session}
		m.MaxTokenTTL = ttl
	})
	require.NoError(t, err)
	for _, name := range []string{"db", "api"} {
		_, err = upsertTestBindingRule(codec, TestDefaultInitialManagementToken, "dc1", method.Name,
			"serviceaccount.name=="+name, structs.BindingRuleBindTypeService, "${serviceaccount.name}")
		require.NoError(t, err)
	}
	return method
}

// refreshLogin logs in with the bearer token.
func refreshLogin(t *testing.T, aclEp *ACL, method, bearer string) structs.ACLToken {
	t.Helper()
	req := structs.ACLLoginRequest{
		Auth:       &structs.ACLLoginParams{AuthMethod: method, BearerToken: bearer},
		Datacenter: "dc1",
	}
	var out structs.ACLToken
	require.NoError(t, aclEp.Login(&req, &out))
	return out
}

// refreshCall refreshes the token with the secret.
func refreshCall(aclEp *ACL, secret, method, bearer string) (structs.ACLToken, error) {
	req := structs.ACLTokenRefreshRequest{
		Auth:         &structs.ACLLoginParams{AuthMethod: method, BearerToken: bearer},
		Datacenter:   "dc1",
		WriteRequest: structs.WriteRequest{Token: secret},
	}
	var out structs.ACLToken
	err := aclEp.Refresh(&req, &out)
	return out, err
}
