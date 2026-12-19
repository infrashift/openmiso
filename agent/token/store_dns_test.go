// SPDX-License-Identifier: MPL-2.0

package token

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/stretchr/testify/require"
)

// TestStore_DNSToken checks the token order of the DNS server: the DNS
// token, then the user token, then the anonymous token (ADR-0034).
func TestStore_DNSToken(t *testing.T) {
	s := new(Store)
	require.Empty(t, s.DNSToken())

	require.True(t, s.UpdateUserToken("user", TokenSourceConfig))
	require.Equal(t, "user", s.DNSToken())
	tok, _ := s.DNSTokenAndSource()
	require.Empty(t, tok)

	require.True(t, s.UpdateDNSToken("dns", TokenSourceAPI))
	require.False(t, s.UpdateDNSToken("dns", TokenSourceAPI))
	require.Equal(t, "dns", s.DNSToken())
	tok, source := s.DNSTokenAndSource()
	require.Equal(t, "dns", tok)
	require.Equal(t, TokenSourceAPI, source)

	// The DNS token does not change the other tokens.
	require.Equal(t, "user", s.UserToken())
	require.Equal(t, "user", s.AgentToken())

	require.True(t, s.UpdateDNSToken("", TokenSourceAPI))
	require.Equal(t, "user", s.DNSToken())
}

func TestStore_DNSTokenNotify(t *testing.T) {
	s := new(Store)
	dnsNotifier := s.Notify(TokenKindDNS)
	userNotifier := s.Notify(TokenKindUser)

	require.True(t, s.UpdateDNSToken("dns", TokenSourceConfig))
	require.Len(t, dnsNotifier.Ch, 1)
	require.Empty(t, userNotifier.Ch)
	<-dnsNotifier.Ch

	require.True(t, s.UpdateUserToken("user", TokenSourceConfig))
	require.Empty(t, dnsNotifier.Ch)
	require.Len(t, userNotifier.Ch, 1)
}

func TestStore_DNSTokenPersistence(t *testing.T) {
	dataDir := testutil.TempDir(t, "datadir")
	logger := logging.NewStderr()
	cfg := Config{EnablePersistence: true, DataDir: dataDir, ACLDNSToken: "from-config"}

	s := new(Store)
	require.NoError(t, s.Load(cfg, logger))
	require.Equal(t, "from-config", s.DNSToken())

	// A token from the configuration is not persisted.
	require.NoError(t, s.WithPersistenceLock(func() error { return nil }))
	tokens, err := readPersistedFromFile(filepath.Join(dataDir, tokensPath))
	require.NoError(t, err)
	require.Empty(t, tokens.DNS)

	require.NoError(t, s.WithPersistenceLock(func() error {
		require.True(t, s.UpdateDNSToken("from-api", TokenSourceAPI))
		return nil
	}))
	tokens, err = readPersistedFromFile(filepath.Join(dataDir, tokensPath))
	require.NoError(t, err)
	require.Equal(t, persistedTokens{DNS: "from-api"}, tokens)

	// After a restart, the persisted token has priority over the configuration.
	restarted := new(Store)
	require.NoError(t, restarted.Load(cfg, logger))
	tok, source := restarted.DNSTokenAndSource()
	require.Equal(t, "from-api", tok)
	require.Equal(t, TokenSourceAPI, source)

	// When the agent does not keep tokens in a file, only the configuration gives the token.
	require.NoError(t, os.Remove(filepath.Join(dataDir, tokensPath)))
	noPersist := new(Store)
	require.NoError(t, noPersist.Load(Config{DataDir: dataDir, ACLDNSToken: "from-config"}, logger))
	require.Equal(t, "from-config", noPersist.DNSToken())
}
