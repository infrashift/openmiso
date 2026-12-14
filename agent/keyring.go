// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/hashicorp/memberlist"
	"github.com/hashicorp/serf/serf"
	"github.com/infrashift/openmiso/agent/config"
	"github.com/infrashift/openmiso/agent/consul"
	"github.com/infrashift/openmiso/agent/structs"
)

const (
	SerfLANKeyring = "serf/local.keyring"
	SerfWANKeyring = "serf/remote.keyring"
)

// setupKeyrings sets up the keyrings of cfg.SerfLANConfig, of
// cfg.SerfWANConfig and of each segment.
func setupKeyrings(cfg *consul.Config, rtConfig *config.RuntimeConfig, logger *slog.Logger) error {
	// First set up the LAN and WAN keyrings.
	if err := setupBaseKeyrings(cfg, rtConfig, logger); err != nil {
		return err
	}

	// With no LAN keyring, the segments have no keyring.
	lanKeyring := cfg.SerfLANConfig.MemberlistConfig.Keyring
	if lanKeyring == nil {
		return nil
	}

	// Copy the LAN keyring into the config of each segment. A segment has no
	// keyring file of its own. The LAN keyring keeps the state, so the two
	// cannot get out of sync.
	k, pk := lanKeyring.GetKeys(), lanKeyring.GetPrimaryKey()
	for _, segment := range cfg.Segments {
		keyring, err := memberlist.NewKeyring(k, pk)
		if err != nil {
			return err
		}
		segment.SerfConfig.MemberlistConfig.Keyring = keyring
	}
	return nil
}

// setupBaseKeyrings sets up the LAN keyring, and for a server with WAN
// federation also the WAN keyring.
func setupBaseKeyrings(cfg *consul.Config, rtConfig *config.RuntimeConfig, logger *slog.Logger) error {
	wan := rtConfig.ServerMode && cfg.SerfWANConfig != nil
	if rtConfig.DisableKeyringFile {
		return loadEncryptKey(cfg, rtConfig.EncryptKey, wan)
	}

	fileLAN := filepath.Join(rtConfig.DataDir, SerfLANKeyring)
	fileWAN := filepath.Join(rtConfig.DataDir, SerfWANKeyring)

	var existingLANKeyring, existingWANKeyring bool
	if rtConfig.EncryptKey != "" {
		var err error
		existingLANKeyring, existingWANKeyring, err = initKeyringFiles(fileLAN, fileWAN, rtConfig.EncryptKey, wan)
		if err != nil {
			return err
		}
	}

	if err := loadKeyringFileAt(cfg.SerfLANConfig, fileLAN); err != nil {
		return err
	}
	if wan {
		if err := loadKeyringFileAt(cfg.SerfWANConfig, fileWAN); err != nil {
			return err
		}
	}

	// Do the checks only when the configuration has an encrypt key.
	if rtConfig.EncryptKey != "" {
		if existingLANKeyring {
			warnIfKeyringMissesKey(logger, cfg.SerfLANConfig, rtConfig.EncryptKey, "LAN")
		}
		if existingWANKeyring {
			warnIfKeyringMissesKey(logger, cfg.SerfWANConfig, rtConfig.EncryptKey, "WAN")
		}
	}
	return nil
}

// initKeyringFiles makes the LAN keyring file, and when wan is true the WAN
// keyring file, when they do not exist. It tells which files existed.
func initKeyringFiles(fileLAN, fileWAN, key string, wan bool) (existingLAN, existingWAN bool, err error) {
	existingLAN, err = initKeyringIfMissing(fileLAN, key)
	if err != nil || !wan {
		return existingLAN, false, err
	}
	existingWAN, err = initKeyringIfMissing(fileWAN, key)
	return existingLAN, existingWAN, err
}

// loadEncryptKey puts the encrypt key in the in-memory LAN keyring, and when
// wan is true also in the WAN keyring. It does this when the keyring file is
// off. An empty key does nothing.
func loadEncryptKey(cfg *consul.Config, key string, wan bool) error {
	if key == "" {
		return nil
	}
	keys := []string{key}
	if err := loadKeyring(cfg.SerfLANConfig, keys); err != nil {
		return err
	}
	if wan {
		return loadKeyring(cfg.SerfWANConfig, keys)
	}
	return nil
}

// initKeyringIfMissing makes the keyring file path with key when the file
// does not exist. It returns true when the file existed.
func initKeyringIfMissing(path, key string) (existing bool, err error) {
	if _, statErr := os.Stat(path); statErr == nil {
		return true, nil
	}
	return false, initKeyring(path, key)
}

// loadKeyringFileAt sets the keyring file of c to path when the file exists,
// and loads the keyring file of c.
func loadKeyringFileAt(c *serf.Config, path string) error {
	if _, err := os.Stat(path); err == nil {
		c.KeyringFile = path
	}
	return loadKeyringFile(c)
}

// warnIfKeyringMissesKey logs a warning when the keyring of c does not have
// key.
func warnIfKeyringMissesKey(logger *slog.Logger, c *serf.Config, key, name string) {
	if keyringIsMissingKey(c.MemberlistConfig.Keyring, key) {
		logger.Warn(" keyring does not include the key in encrypt_file, the agent uses the keyring", "keyring", name)
	}
}

// initKeyring will create a keyring file at a given path.
func initKeyring(path, key string) error {
	var keys []string

	if keyBytes, err := decodeStringKey(key); err != nil {
		return fmt.Errorf("Invalid key: %s", err)
	} else if err := memberlist.ValidateKey(keyBytes); err != nil {
		return fmt.Errorf("Invalid key: %s", err)
	}

	// Just exit if the file already exists.
	if _, err := os.Stat(path); err == nil {
		return nil
	}

	keys = append(keys, key)
	keyringBytes, err := json.Marshal(keys)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}

	fh, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer fh.Close()

	if _, err := fh.Write(keyringBytes); err != nil {
		os.Remove(path)
		return err
	}

	return nil
}

// loadKeyringFile will load a gossip encryption keyring out of a file. The file
// must be in JSON format and contain a list of encryption key strings.
func loadKeyringFile(c *serf.Config) error {
	if c.KeyringFile == "" {
		return nil
	}

	if _, err := os.Stat(c.KeyringFile); err != nil {
		return err
	}

	keyringData, err := os.ReadFile(c.KeyringFile)
	if err != nil {
		return err
	}

	keys := make([]string, 0)
	if err := json.Unmarshal(keyringData, &keys); err != nil {
		return err
	}

	return loadKeyring(c, keys)
}

// loadKeyring takes a list of base64-encoded strings and installs them in the
// given Serf's keyring.
func loadKeyring(c *serf.Config, keys []string) error {
	keysDecoded := make([][]byte, len(keys))
	for i, key := range keys {
		keyBytes, err := decodeStringKey(key)
		if err != nil {
			return err
		}
		keysDecoded[i] = keyBytes
	}

	if len(keysDecoded) == 0 {
		return fmt.Errorf("no keys present in keyring: %s", c.KeyringFile)
	}

	keyring, err := memberlist.NewKeyring(keysDecoded, keysDecoded[0])
	if err != nil {
		return err
	}

	c.MemberlistConfig.Keyring = keyring
	return nil
}

func decodeStringKey(key string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(key)
}

// keyringProcess is used to abstract away the semantic similarities in
// performing various operations on the encryption keyring.
func (a *Agent) keyringProcess(args *structs.KeyringRequest) (*structs.KeyringResponses, error) {
	var reply structs.KeyringResponses

	if err := a.RPC(context.Background(), "Internal.KeyringOperation", args, &reply); err != nil {
		return &reply, err
	}

	return &reply, nil
}

// ParseRelayFactor validates and converts the given relay factor to uint8
func ParseRelayFactor(n int) (uint8, error) {
	if n < 0 || n > 5 {
		return 0, fmt.Errorf("Relay factor must be in range: [0, 5]")
	}
	return uint8(n), nil
}

// ValidateLocalOnly validates the local-only flag, requiring that it only be
// set for list requests.
func ValidateLocalOnly(local bool, list bool) error {
	if local && !list {
		return fmt.Errorf("local-only can only be set for list requests")
	}
	return nil
}

// ListKeys lists out all keys installed on the collective Consul cluster. This
// includes both servers and clients in all DC's.
func (a *Agent) ListKeys(token string, localOnly bool, relayFactor uint8) (*structs.KeyringResponses, error) {
	args := structs.KeyringRequest{Operation: structs.KeyringList, LocalOnly: localOnly}
	parseKeyringRequest(&args, token, relayFactor)
	return a.keyringProcess(&args)
}

// InstallKey installs a new gossip encryption key
func (a *Agent) InstallKey(key, token string, relayFactor uint8) (*structs.KeyringResponses, error) {
	args := structs.KeyringRequest{Key: key, Operation: structs.KeyringInstall}
	parseKeyringRequest(&args, token, relayFactor)
	return a.keyringProcess(&args)
}

// UseKey changes the primary encryption key used to encrypt messages
func (a *Agent) UseKey(key, token string, relayFactor uint8) (*structs.KeyringResponses, error) {
	args := structs.KeyringRequest{Key: key, Operation: structs.KeyringUse}
	parseKeyringRequest(&args, token, relayFactor)
	return a.keyringProcess(&args)
}

// RemoveKey will remove a gossip encryption key from the keyring
func (a *Agent) RemoveKey(key, token string, relayFactor uint8) (*structs.KeyringResponses, error) {
	args := structs.KeyringRequest{Key: key, Operation: structs.KeyringRemove}
	parseKeyringRequest(&args, token, relayFactor)
	return a.keyringProcess(&args)
}

func parseKeyringRequest(req *structs.KeyringRequest, token string, relayFactor uint8) {
	req.Token = token
	req.RelayFactor = relayFactor
}

// keyringIsMissingKey checks whether a key is part of a keyring. Returns true
// if it is not included.
func keyringIsMissingKey(keyring *memberlist.Keyring, key string) bool {
	k1, err := decodeStringKey(key)
	if err != nil {
		return true
	}
	for _, k2 := range keyring.GetKeys() {
		if bytes.Equal(k1, k2) {
			return false
		}
	}
	return true
}
