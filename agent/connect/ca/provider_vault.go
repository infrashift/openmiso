// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/hashicorp/go-hclog"
	vaultapi "github.com/openbao/openbao/api/v2"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib"
	"github.com/infrashift/openmiso/lib/decode"
	"github.com/infrashift/openmiso/lib/retry"
)

// The name of the leaf cert role, and the Vault auth method types that the
// provider knows.
const (
	// VaultCALeafCertRole is the name of the Vault role that signs leaf certs.
	VaultCALeafCertRole = "leaf-cert"

	VaultAuthMethodTypeAppRole      = "approle"
	VaultAuthMethodTypeAWS          = "aws"
	VaultAuthMethodTypeAzure        = "azure"
	VaultAuthMethodTypeCloudFoundry = "cf"
	VaultAuthMethodTypeGitHub       = "github"
	VaultAuthMethodTypeGCP          = "gcp"
	VaultAuthMethodTypeJWT          = "jwt"
	VaultAuthMethodTypeKerberos     = "kerberos"
	VaultAuthMethodTypeKubernetes   = "kubernetes"
	VaultAuthMethodTypeLDAP         = "ldap"
	VaultAuthMethodTypeOCI          = "oci"
	VaultAuthMethodTypeOkta         = "okta"
	VaultAuthMethodTypeRadius       = "radius"
	VaultAuthMethodTypeTLS          = "cert"
	VaultAuthMethodTypeToken        = "token"
	VaultAuthMethodTypeUserpass     = "userpass"

	defaultK8SServiceAccountTokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token" //nolint:gosec // G101: a file path, not a credential.
)

// The field names of the Vault PKI API.
const (
	pkiFieldCertificate = "certificate"
	pkiFieldCSR         = "csr"
	pkiFieldKeyType     = "key_type"
	pkiFieldTTL         = "ttl"
)

// ErrBackendNotMounted tells that the PKI mount does not exist.
//
// semscope: allow(NASA-P10-06) callers compare errors with this sentinel value
var ErrBackendNotMounted = errors.New("backend not mounted")

// ErrBackendNotInitialized tells that the PKI mount has no CA cert.
//
// semscope: allow(NASA-P10-06) callers compare errors with this sentinel value
var ErrBackendNotInitialized = errors.New("backend not initialized")

// VaultProvider is the CA provider that uses the PKI secrets engine of Vault
// or OpenBao.
type VaultProvider struct {
	config *structs.VaultCAProviderConfig

	client *vaultapi.Client

	baseNamespace string

	// stopWatcher stops the token renew goroutine.
	//
	// semscope: allow(NASA-P10-09) the cancel function of the token renew goroutine
	stopWatcher func()

	isPrimary bool
	clusterID string
	spiffeID  *connect.SpiffeIDSigning
	logger    hclog.Logger

	// authFileDirs lists the directories that the auth method can read.
	authFileDirs []string

	// isConsulMountedIntermediate tells if we must tune the mount when the
	// VaultProvider gets a new configuration. It is only a "best guess" that
	// this instance made the intermediate mount. It cannot tell if a previous
	// instance or an external tool made a mount that exists.
	isConsulMountedIntermediate bool
}

// semscope: allow(NASA-P10-06) a compile-time check that VaultProvider is a Provider
var _ Provider = (*VaultProvider)(nil)

// NewVaultProvider returns a new VaultProvider.
func NewVaultProvider(logger hclog.Logger) *VaultProvider {
	return &VaultProvider{
		stopWatcher: func() {},
		logger:      logger,
	}
}

func vaultTLSConfig(config *structs.VaultCAProviderConfig) *vaultapi.TLSConfig {
	return &vaultapi.TLSConfig{
		CACert:        config.CAFile,
		CAPath:        config.CAPath,
		ClientCert:    config.CertFile,
		ClientKey:     config.KeyFile,
		Insecure:      config.TLSSkipVerify,
		TLSServerName: config.TLSServerName,
	}
}

// Configure sets up the provider with the given configuration. You can
// call Configure more than one time to configure the provider again.
func (v *VaultProvider) Configure(cfg ProviderConfig) error { //nolint:gocritic // hugeParam: Configure implements Provider.
	config, err := ParseVaultCAConfig(cfg.RawConfig)
	if err != nil {
		return err
	}
	client, err := newVaultClient(config, cfg.AuthFileDirs)
	if err != nil {
		return err
	}
	if config.Namespace != "" {
		v.baseNamespace = config.Namespace
	}

	v.config = config
	v.client = client
	v.isPrimary = cfg.IsPrimary
	v.clusterID = cfg.ClusterID
	v.authFileDirs = cfg.AuthFileDirs
	v.spiffeID = connect.SpiffeIDSigningForCluster(v.clusterID)

	if err := v.startTokenRenewal(client, config); err != nil {
		return err
	}

	// Update the intermediate (managed) PKI mount and role
	if err := v.setupIntermediatePKIPath(); err != nil {
		if v.stopWatcher != nil {
			v.stopWatcher()
		}
		return err
	}

	return nil
}

// newVaultClient makes the Vault client of the config. It logs in with the
// auth method of the config, if there is one, and sets config.Token.
func newVaultClient(config *structs.VaultCAProviderConfig, authFileDirs []string) (*vaultapi.Client, error) {
	clientConf := &vaultapi.Config{
		Address: config.Address,
	}
	err := clientConf.ConfigureTLS(vaultTLSConfig(config))
	if err != nil {
		return nil, err
	}
	client, err := vaultapi.NewClient(clientConf)
	if err != nil {
		return nil, err
	}

	// We don't want to set the namespace if it's empty to prevent potential
	// unknown behavior (what does Vault do with an empty namespace). The Vault
	// client also makes sure the inputs are not empty strings so let's do the
	// same.
	if config.Namespace != "" {
		client.SetNamespace(config.Namespace)
	}

	if config.AuthMethod != nil {
		loginResp, loginErr := vaultLogin(context.Background(), client, config.AuthMethod, authFileDirs)
		if loginErr != nil {
			return nil, loginErr
		}
		config.Token = loginResp.Auth.ClientToken
	}
	client.SetToken(config.Token)
	return client, nil
}

// startTokenRenewal starts the token renew goroutine, if Vault can renew the
// token or the config has an auth method.
func (v *VaultProvider) startTokenRenewal(client *vaultapi.Client, config *structs.VaultCAProviderConfig) error {
	// Look up the token to see if we can auto-renew its lease.
	secret, err := client.Auth().Token().LookupSelf()
	if err != nil {
		return err
	}
	if secret == nil {
		return errors.New("could not look up Vault provider token: not found")
	}
	var token struct {
		Renewable bool
		TTL       int
	}
	err = mapstructure.Decode(secret.Data, &token)
	if err != nil {
		return err
	}

	// Set up a renewer to renew the token automatically, if supported.
	if !token.Renewable && config.AuthMethod == nil {
		return nil
	}
	lifetimeWatcher, err := client.NewLifetimeWatcher(&vaultapi.LifetimeWatcherInput{
		Secret: &vaultapi.Secret{
			Auth: &vaultapi.SecretAuth{
				ClientToken:   config.Token,
				Renewable:     token.Renewable,
				LeaseDuration: secret.LeaseDuration,
			},
		},
		Increment:     token.TTL,
		RenewBehavior: vaultapi.RenewBehaviorIgnoreErrors,
	})
	if err != nil {
		return fmt.Errorf("error beginning Vault provider token renewal: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	if v.stopWatcher != nil {
		// stop the watcher loop that runs, if we configure again
		v.stopWatcher()
	}
	v.stopWatcher = cancel
	// NOTE: Each code path after v.renewToken(...) that returns an error
	// _must_ call v.stopWatcher(). If it does not, and the CA start fails and
	// runs again later, the renew goroutine stays (a leak).
	go v.renewToken(ctx, lifetimeWatcher)
	return nil
}

// ValidateConfigUpdate returns an error if the new config changes the key type
// or the key bits of the root CA without a change of RootPKIPath.
func (v *VaultProvider) ValidateConfigUpdate(prevRaw, nextRaw map[string]interface{}) error {
	prev, err := ParseVaultCAConfig(prevRaw)
	if err != nil {
		return fmt.Errorf("failed to parse existing CA config: %w", err)
	}
	next, err := ParseVaultCAConfig(nextRaw)
	if err != nil {
		return fmt.Errorf("failed to parse new CA config: %w", err)
	}

	if prev.RootPKIPath != next.RootPKIPath {
		return nil
	}

	if prev.PrivateKeyType != "" && prev.PrivateKeyType != connect.DefaultPrivateKeyType {
		if prev.PrivateKeyType != next.PrivateKeyType {
			return fmt.Errorf("cannot update the PrivateKeyType field without changing RootPKIPath")
		}
	}

	if prev.PrivateKeyBits != 0 && prev.PrivateKeyBits != connect.DefaultPrivateKeyBits {
		if prev.PrivateKeyBits != next.PrivateKeyBits {
			return fmt.Errorf("cannot update the PrivateKeyBits field without changing RootPKIPath")
		}
	}
	return nil
}

// renewToken uses a vaultapi.LifetimeWatcher to renew the lease of our token
// again and again. If Vault does not renew the token and the config has an auth
// method, it logs in to Vault again with the auth method. Then it starts the
// renewer again with the new token.
func (v *VaultProvider) renewToken(ctx context.Context, watcher *vaultapi.LifetimeWatcher) {
	go watcher.Start()
	defer watcher.Stop()

	// These values start the exponential backoff immediately. The
	// Vault client has its own retries, so this retry is mostly to
	// prevent too many resource requests and too many log lines.
	retrier := retry.Waiter{
		MinFailures: 1,
		MinWait:     1 * time.Second,
		Jitter:      retry.NewJitter(20),
	}

	// semscope: allow(NASA-P10-02) the token renewal event loop runs until the caller cancels the context
	for {
		select {
		case <-ctx.Done():
			return

		case err := <-watcher.DoneCh():
			// Watcher has stopped
			if err != nil {
				v.logger.Error("Error renewing token for Vault provider", "error", err, "retries", retrier.Failures())
			}

			// The vault watcher has its own retry logic. But with a Vault token that is
			// not valid, the watcher sent an error to watcher.DoneCh() immediately. Then
			// we started the watcher again and again in a fast loop.
			if waitErr := retrier.Wait(ctx); waitErr != nil {
				// the only possible error is a cancelled context
				return
			}

			watcher = v.reloginWatcher(ctx, watcher)
			go watcher.Start()

		case <-watcher.RenewCh():
			retrier.Reset()
			v.logger.Info("Successfully renewed token for Vault provider")
		}
	}
}

// reloginWatcher logs in to Vault again with the auth method of the config,
// and returns a new watcher for the new token. If the config has no auth
// method, or the login fails, it returns the old watcher.
func (v *VaultProvider) reloginWatcher(ctx context.Context, watcher *vaultapi.LifetimeWatcher) *vaultapi.LifetimeWatcher {
	if v.config.AuthMethod == nil {
		return watcher
	}

	// Log in to Vault with the auth method.
	loginResp, err := vaultLogin(ctx, v.client, v.config.AuthMethod, v.authFileDirs)
	if err != nil {
		v.logger.Error("Error logging in to Vault with the auth method",
			"auth_method", v.config.AuthMethod.Type,
			"error", err,
		)
		return watcher
	}

	// Set the new token for the vault client.
	v.client.SetToken(loginResp.Auth.ClientToken)
	v.logger.Info("Successfully re-authenticated with Vault using auth method")

	// Make the new watcher for the new token.
	newWatcher, err := v.client.NewLifetimeWatcher(&vaultapi.LifetimeWatcherInput{
		Secret:        loginResp,
		RenewBehavior: vaultapi.RenewBehaviorIgnoreErrors,
	})
	if err != nil {
		// Keep the old watcher. A nil watcher stops the server.
		v.logger.Error("Error starting token renewal process", "error", err)
		return watcher
	}
	return newWatcher
}

// State implements Provider. Vault provider needs no state other than the
// user-provided config currently.
func (v *VaultProvider) State() (map[string]string, error) {
	return nil, nil
}

// GenerateCAChain mounts and initializes a new root PKI backend if needed.
func (v *VaultProvider) GenerateCAChain() (string, error) {
	if !v.isPrimary {
		return "", errors.New("provider is not the root certificate authority")
	}

	// Set up the root PKI backend if necessary.
	rootPEM, err := v.getCA(v.config.RootPKINamespace, v.config.RootPKIPath)
	switch {
	case errors.Is(err, ErrBackendNotMounted):
		err = v.mountRootPKI()
		if err != nil {
			return "", err
		}
		rootPEM, err = v.generateRoot()
	case errors.Is(err, ErrBackendNotInitialized):
		rootPEM, err = v.generateRoot()
	case err != nil:
		err = fmt.Errorf("unexpected error while setting root PKI backend: %w", err)
	}
	if err != nil {
		return "", err
	}

	rootChain, err := v.getCAChain(v.config.RootPKINamespace, v.config.RootPKIPath)
	if err != nil {
		return "", err
	}

	// Workaround for a bug in the Vault PKI API.
	// See https://github.com/hashicorp/vault/issues/13489
	if rootChain == "" {
		rootChain = rootPEM
	}

	return rootChain, nil
}

// mountRootPKI mounts the root PKI backend.
func (v *VaultProvider) mountRootPKI() error {
	err := v.mountNamespaced(v.config.RootPKINamespace, v.config.RootPKIPath, &vaultapi.MountInput{
		Type:        "pki",
		Description: "root CA backend for OpenMiso Connect",
		Config: vaultapi.MountConfigInput{
			// the max lease ttl is the maximum ttl of the secrets that the engine makes.
			// the default lease ttl *always* sets the ttl to v.config.RootCertTTL
			// https://www.vaultproject.io/docs/secrets/pki#configure-a-ca-certificate
			MaxLeaseTTL:     v.config.RootCertTTL.String(),
			DefaultLeaseTTL: v.config.RootCertTTL.String(),
		},
	})
	if err != nil {
		return fmt.Errorf("failed to mount root CA backend: %w", err)
	}
	return nil
}

// generateRoot makes the root CA in the root PKI backend and returns its cert.
func (v *VaultProvider) generateRoot() (string, error) {
	uid, err := connect.CompactUID()
	if err != nil {
		return "", err
	}
	resp, err := v.writeNamespaced(v.config.RootPKINamespace, v.config.RootPKIPath+"root/generate/internal", map[string]interface{}{
		"common_name":   connect.CACN("vault", uid, v.clusterID, v.isPrimary),
		"uri_sans":      v.spiffeID.URI().String(),
		pkiFieldKeyType: v.config.PrivateKeyType,
		"key_bits":      v.config.PrivateKeyBits,
	})
	if err != nil {
		return "", fmt.Errorf("failed to initialize root CA: %w", err)
	}
	if resp == nil {
		return "", errors.New("empty response from Vault when generating the root CA")
	}
	rootPEM, ok := resp.Data[pkiFieldCertificate].(string)
	if !ok {
		return "", fmt.Errorf("unexpected response from Vault: %v", resp.Data[pkiFieldCertificate])
	}
	return rootPEM, nil
}

// GenerateIntermediateCSR creates a private key and generates a CSR
// for the root of another datacenter to sign. It replaces the intermediate
// backend.
func (v *VaultProvider) GenerateIntermediateCSR() (csrPEM, keyID string, err error) {
	if v.isPrimary {
		return "", "", errors.New("provider is the root certificate authority, " +
			"cannot generate an intermediate CSR")
	}

	return v.generateIntermediateCSR()
}

func (v *VaultProvider) setupIntermediatePKIPath() error {
	mountConfig := vaultapi.MountConfigInput{
		MaxLeaseTTL: v.config.IntermediateCertTTL.String(),
	}

	_, err := v.getCA(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath)
	switch {
	case err == nil:
		v.tuneIntermediatePKI(&mountConfig)
	case errors.Is(err, ErrBackendNotMounted):
		if mountErr := v.mountIntermediatePKI(&mountConfig); mountErr != nil {
			return mountErr
		}
	case errors.Is(err, ErrBackendNotInitialized):
		// At the first call to setupIntermediatePKIPath, the backend has no
		// intermediate yet. The mount is ready, so we can ignore
		// this error.
	default:
		return fmt.Errorf("unexpected error while fetching intermediate CA: %w", err)
	}

	// Create the role that issues leaf certs
	rolePath := v.config.IntermediatePKIPath + "roles/" + VaultCALeafCertRole
	_, err = v.writeNamespaced(v.config.IntermediatePKINamespace, rolePath, map[string]interface{}{
		"allow_any_name":   true,
		"allowed_uri_sans": "spiffe://*",
		pkiFieldKeyType:    "any",
		"max_ttl":          v.config.LeafCertTTL.String(),
		"no_store":         true,
		"require_cn":       false,
	})

	// enable auto-tidy with tidy_expired_issuers
	v.autotidyIssuers(v.config.IntermediatePKIPath)

	return err
}

// mountIntermediatePKI mounts the intermediate PKI backend.
func (v *VaultProvider) mountIntermediatePKI(mountConfig *vaultapi.MountConfigInput) error {
	err := v.mountNamespaced(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath, &vaultapi.MountInput{
		Type:        "pki",
		Description: "intermediate CA backend for OpenMiso Connect",
		Config:      *mountConfig,
	})
	if err != nil {
		return fmt.Errorf("failed to mount intermediate PKI backend: %w", err)
	}
	// We use this to know if we must tune the mount
	// when the VaultProvider gets a new configuration.
	v.isConsulMountedIntermediate = true
	return nil
}

// tuneIntermediatePKI tunes the intermediate PKI mount that exists. A failure
// is not fatal, so it only logs it.
func (v *VaultProvider) tuneIntermediatePKI(mountConfig *vaultapi.MountConfigInput) {
	v.logger.Info("Found existing Intermediate PKI path mount",
		"namespace", v.config.IntermediatePKINamespace,
		"path", v.config.IntermediatePKIPath,
	)

	// This codepath requires the Vault policy:
	//
	//   path "/sys/mounts/<intermediate_pki_path>/tune" {
	//     capabilities = [ "update" ]
	//   }
	//
	err := v.tuneMountNamespaced(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath, mountConfig)
	if err == nil {
		return
	}
	if v.isConsulMountedIntermediate {
		v.logger.Warn("Intermediate PKI path was mounted by OpenMiso but could not be tuned",
			"namespace", v.config.IntermediatePKINamespace,
			"path", v.config.IntermediatePKIPath,
			"error", err,
		)
		return
	}
	v.logger.Debug("Failed to tune Intermediate PKI mount. 403 Forbidden is expected if OpenMiso does not have tune capabilities for the Intermediate PKI mount (i.e. using Vault-managed policies)",
		"namespace", v.config.IntermediatePKINamespace,
		"path", v.config.IntermediatePKIPath,
		"error", err,
	)
}

// generateIntermediateCSR returns the CSR and key_id (only present in
// Vault 1.11+) or any errors encountered.
func (v *VaultProvider) generateIntermediateCSR() (csrPEM, keyID string, err error) {
	// Generate a new intermediate CSR for the root to sign.
	uid, err := connect.CompactUID()
	if err != nil {
		return "", "", err
	}
	data, err := v.writeNamespaced(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath+"intermediate/generate/internal", map[string]interface{}{
		"common_name":   connect.CACN("vault", uid, v.clusterID, v.isPrimary),
		pkiFieldKeyType: v.config.PrivateKeyType,
		"key_bits":      v.config.PrivateKeyBits,
		"uri_sans":      v.spiffeID.URI().String(),
	})
	if err != nil {
		return "", "", err
	}
	if data == nil || data.Data[pkiFieldCSR] == "" {
		return "", "", errors.New("got empty value when generating intermediate CSR")
	}
	csr, ok := data.Data[pkiFieldCSR].(string)
	if !ok {
		return "", "", errors.New("csr result is not a string")
	}
	// Vault 1.11+ returns a "key_id" field. It helps to find
	// the correct issuer to set as default.
	// https://github.com/hashicorp/vault/blob/e445c8b4f58dc20a0316a7fd1b5725b401c3b17a/builtin/logical/pki/path_intermediate.go#L154
	if rawKeyID, ok := data.Data["key_id"]; ok {
		id, ok := rawKeyID.(string)
		if !ok {
			return "", "", errors.New("key_id is not a string")
		}
		return csr, id, nil
	}
	return csr, "", nil
}

// SetIntermediate writes the given intermediate and root certificates to the
// intermediate backend (as a chain).
func (v *VaultProvider) SetIntermediate(intermediatePEM, rootPEM, keyID string) error {
	if v.isPrimary {
		return errors.New("cannot set an intermediate using another root in the primary datacenter")
	}

	err := validateSetIntermediate(intermediatePEM, rootPEM, v.spiffeID)
	if err != nil {
		return err
	}

	importResp, err := v.writeNamespaced(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath+"intermediate/set-signed", map[string]interface{}{
		pkiFieldCertificate: intermediatePEM,
	})
	if err != nil {
		return err
	}

	// Vault 1.11+ returns a non-nil response from intermediate/set-signed
	if importResp != nil {
		err := v.setDefaultIntermediateIssuer(importResp, keyID)
		if err != nil {
			return fmt.Errorf("failed to update default intermediate issuer: %w", err)
		}
	}

	return nil
}

// ActiveLeafSigningCert returns the current intermediate certificate.
func (v *VaultProvider) ActiveLeafSigningCert() (string, error) {
	cert, err := v.getCA(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath)

	// We expect this error at the first call to initializeSecondaryCA.
	// It means that the backend mount exists and is ready, but
	// there is no intermediate.
	// We ignore this error, because the caller cannot do anything
	// about it. But the caller must accept the empty cert and
	// create an intermediate CA.
	if errors.Is(err, ErrBackendNotInitialized) {
		return "", nil
	}
	return cert, err
}

// getCA returns the raw CA cert for the given endpoint if there is one.
// We must use the raw NewRequest call here, not Logical().Read. The
// endpoint returns only the raw PEM text of the CA cert, not the usual
// format of the secrets endpoints.
func (v *VaultProvider) getCA(namespace, path string) (string, error) {
	root, err := v.readRaw(namespace, path+"/ca/pem")
	if err != nil {
		return "", err
	}
	if root == "" {
		return "", ErrBackendNotInitialized
	}
	return root, nil
}

// readRaw reads the raw body of a Vault endpoint, with a new line at the end.
// It returns ErrBackendNotMounted when the endpoint does not exist.
func (v *VaultProvider) readRaw(namespace, path string) (string, error) {
	resp, err := v.client.WithNamespace(v.getNamespace(namespace)).Logical().ReadRaw(path)
	if resp != nil {
		defer v.closeBody(resp.Body)
	}
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		return "", ErrBackendNotMounted
	}
	if err != nil {
		return "", err
	}
	if resp == nil {
		return "", fmt.Errorf("empty response from Vault for %s", path)
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return lib.EnsureTrailingNewline(string(raw)), nil
}

// closeBody closes a response body. A close error does not change the
// result, so closeBody only logs it.
func (v *VaultProvider) closeBody(body io.Closer) {
	if err := body.Close(); err != nil {
		v.logger.Debug("failed to close the Vault response body", "error", err)
	}
}

// getCAChain returns the raw CA chain of the given endpoint.
func (v *VaultProvider) getCAChain(namespace, path string) (string, error) {
	return v.readRaw(namespace, path+"/ca_chain")
}

// GenerateLeafSigningCert mounts the configured intermediate PKI backend if
// necessary. Then it makes a new CA CSR, signs it with the root PKI backend,
// and sets the intermediate backend to use that new certificate.
func (v *VaultProvider) GenerateLeafSigningCert() (string, error) {
	csr, keyID, err := v.generateIntermediateCSR()
	if err != nil {
		return "", err
	}

	// Sign the CSR with the root backend.
	intermediate, err := v.writeNamespaced(v.config.RootPKINamespace, v.config.RootPKIPath+"root/sign-intermediate", map[string]interface{}{
		pkiFieldCSR:      csr,
		"use_csr_values": true,
		"format":         "pem_bundle",
		pkiFieldTTL:      v.config.IntermediateCertTTL.String(),
	})
	if err != nil {
		return "", err
	}
	if intermediate == nil || intermediate.Data[pkiFieldCertificate] == "" {
		return "", errors.New("got empty value when generating intermediate certificate")
	}

	// Set the intermediate backend to use the new certificate.
	importResp, err := v.writeNamespaced(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath+"intermediate/set-signed", map[string]interface{}{
		pkiFieldCertificate: intermediate.Data[pkiFieldCertificate],
	})
	if err != nil {
		return "", err
	}

	// Vault 1.11+ returns a non-nil response from intermediate/set-signed
	if importResp != nil {
		err := v.setDefaultIntermediateIssuer(importResp, keyID)
		if err != nil {
			return "", fmt.Errorf("failed to update default intermediate issuer: %w", err)
		}
	}

	return v.ActiveLeafSigningCert()
}

// setDefaultIntermediateIssuer updates the default issuer for the
// intermediate CA. Vault 1.11+ supports more than one issuer, and it does
// not replace the default issuer when we call
// generateIntermediateCSR (intermediate/generate/internal).
//
// The response of [/intermediate/set-signed] must have a "mapping"
// data field. We compare it with the keyId that
// [/intermediate/generate/internal] returns.
//
// After it writes a new default issuer, this function also removes
// the previous default issuer and its key.
//
// [/intermediate/set-signed]: https://developer.hashicorp.com/vault/api-docs/secret/pki#import-ca-certificates-and-keys
// [/intermediate/generate/internal]: https://developer.hashicorp.com/vault/api-docs/secret/pki#generate-intermediate-csr
func (v *VaultProvider) setDefaultIntermediateIssuer(vaultResp *vaultapi.Secret, keyID string) error {
	intermediateID, err := issuerForKey(vaultResp, keyID)
	if err != nil {
		return err
	}

	// For Vault 1.11+, do a GET and then a POST. Then we do not change fields
	// such as `default_follows_latest_issuer`.
	// https://developer.hashicorp.com/vault/api-docs/secret/pki#default_follows_latest_issuer
	resp, err := v.readNamespaced(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath+"config/issuers")
	if err != nil {
		return fmt.Errorf("could not read from /config/issuers: %w", err)
	}
	if resp == nil {
		return errors.New("empty Vault response from /pki/config/issuers")
	}
	issuersConf := resp.Data
	prevIssuer, ok := issuersConf["default"].(string)
	if !ok {
		return errors.New("unexpected type for 'default' value in Vault response from /pki/config/issuers")
	}

	if prevIssuer == intermediateID {
		return nil
	}

	// Overwrite the default issuer
	issuersConf["default"] = intermediateID
	_, err = v.writeNamespaced(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath+"config/issuers", issuersConf)
	if err != nil {
		return fmt.Errorf("could not write default issuer to /config/issuers: %w", err)
	}
	return v.deleteIssuer(prevIssuer)
}

// issuerForKey returns the issuer ID of keyID in the "mapping" field of a
// response from /intermediate/set-signed.
func issuerForKey(vaultResp *vaultapi.Secret, keyID string) (string, error) {
	if vaultResp.Data["mapping"] == nil {
		return "", errors.New("expected Vault response data to have a 'mapping' key")
	}
	if keyID == "" {
		return "", errors.New("expected non-empty keyId")
	}

	mapping, ok := vaultResp.Data["mapping"].(map[string]any)
	if !ok {
		return "", errors.New("unexpected type for 'mapping' value in Vault response")
	}

	// The name of the value in this KV pair is "key"
	for issuer, key := range mapping {
		if key == keyID {
			// Expect to find the key_id we got from Vault when we
			// generated the intermediate CSR.
			return issuer, nil
		}
	}
	return "", fmt.Errorf("could not find key_id %q in response from vault", keyID)
}

// deleteIssuer deletes a previous issuer and its key. A failed delete is not
// fatal, so it only logs it.
func (v *VaultProvider) deleteIssuer(prevIssuer string) error {
	// Find the key_id of the previous issuer. In Consul, issuers have 1:1 relationship with
	// keys so we can delete issuer first then the key.
	resp, err := v.readNamespaced(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath+"issuer/"+prevIssuer)
	if err != nil {
		return fmt.Errorf("could not read issuer %q: %w", prevIssuer, err)
	}
	if resp == nil {
		return fmt.Errorf("empty Vault response for issuer %q", prevIssuer)
	}
	prevKeyID, ok := resp.Data["key_id"].(string)
	if !ok {
		return errors.New("unexpected type for 'key_id' value in Vault response")
	}

	// Delete the previous default issuer, so that the number of unused
	// issuers does not become too large.
	_, err = v.deleteNamespaced(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath+"issuer/"+prevIssuer)
	if err != nil {
		v.logger.Warn("Could not delete previous issuer. Manually delete from Vault to prevent the list of issuers from growing too large.",
			"prev_issuer_id", prevIssuer,
			"error", err)
	}

	// We can delete a key only when no issuer refers to it.
	_, err = v.deleteNamespaced(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath+"key/"+prevKeyID)
	if err != nil {
		v.logger.Warn("Could not delete previous key. Manually delete from Vault to prevent the list of keys from growing too large.",
			"prev_key_id", prevKeyID,
			"error", err)
	}

	return nil
}

// Sign calls the configured role in the intermediate PKI backend to issue
// a new leaf certificate for the given CSR. The result includes the
// intermediate CA cert that signs it.
func (v *VaultProvider) Sign(csr *x509.CertificateRequest) (string, error) {
	connect.HackSANExtensionForCSR(csr)

	var pemBuf bytes.Buffer
	if err := pem.Encode(&pemBuf, &pem.Block{Type: pemTypeCertificateRequest, Bytes: csr.Raw}); err != nil {
		return "", err
	}

	// Use the leaf cert role to sign a new cert for this CSR.
	response, err := v.writeNamespaced(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath+"sign/"+VaultCALeafCertRole, map[string]interface{}{
		pkiFieldCSR: pemBuf.String(),
		pkiFieldTTL: v.config.LeafCertTTL.String(),
	})
	if err != nil {
		return "", fmt.Errorf("error issuing cert: %w", err)
	}
	if response == nil || response.Data[pkiFieldCertificate] == "" || response.Data["issuing_ca"] == "" {
		return "", errors.New("certificate info returned from Vault was blank")
	}

	cert, ok := response.Data[pkiFieldCertificate].(string)
	if !ok {
		return "", errors.New("certificate was not a string")
	}
	return lib.EnsureTrailingNewline(cert), nil
}

// SignIntermediate returns a signed CA certificate with a path length limit
// of 0. Then nobody can use the certificate to sign more CA certs.
func (v *VaultProvider) SignIntermediate(csr *x509.CertificateRequest) (string, error) {
	err := validateSignIntermediate(csr, v.spiffeID)
	if err != nil {
		return "", err
	}

	var pemBuf bytes.Buffer
	err = pem.Encode(&pemBuf, &pem.Block{Type: pemTypeCertificateRequest, Bytes: csr.Raw})
	if err != nil {
		return "", err
	}

	// Sign the CSR with the root backend.
	data, err := v.writeNamespaced(v.config.RootPKINamespace, v.config.RootPKIPath+"root/sign-intermediate", map[string]interface{}{
		pkiFieldCSR:       pemBuf.String(),
		"use_csr_values":  true,
		"format":          "pem_bundle",
		"max_path_length": 0,
		pkiFieldTTL:       v.config.IntermediateCertTTL.String(),
	})
	if err != nil {
		return "", err
	}
	if data == nil || data.Data[pkiFieldCertificate] == "" {
		return "", errors.New("got empty value when generating intermediate certificate")
	}

	intermediate, ok := data.Data[pkiFieldCertificate].(string)
	if !ok {
		return "", errors.New("signed intermediate result is not a string")
	}

	return lib.EnsureTrailingNewline(intermediate), nil
}

// CrossSignCA takes a CA certificate and cross-signs it to form a trust chain
// back to our active root.
func (v *VaultProvider) CrossSignCA(cert *x509.Certificate) (string, error) {
	rootPEM, err := v.getCA(v.config.RootPKINamespace, v.config.RootPKIPath)
	if err != nil {
		return "", fmt.Errorf("failed to get root CA: %w", err)
	}
	rootCert, err := connect.ParseCert(rootPEM)
	if err != nil {
		return "", fmt.Errorf("error parsing root cert: %w", err)
	}
	if rootCert.NotAfter.Before(time.Now()) {
		return "", errors.New("root certificate is expired")
	}

	var pemBuf bytes.Buffer
	err = pem.Encode(&pemBuf, &pem.Block{Type: pemTypeCertificate, Bytes: cert.Raw})
	if err != nil {
		return "", err
	}

	// Have the root PKI backend sign this cert.
	response, err := v.writeNamespaced(v.config.RootPKINamespace, v.config.RootPKIPath+"root/sign-self-issued", map[string]interface{}{
		pkiFieldCertificate: pemBuf.String(),
	})
	if err != nil {
		return "", fmt.Errorf("error having Vault cross-sign cert: %w", err)
	}
	if response == nil || response.Data[pkiFieldCertificate] == "" {
		return "", errors.New("certificate info returned from Vault was blank")
	}

	xcCert, ok := response.Data[pkiFieldCertificate].(string)
	if !ok {
		return "", errors.New("certificate was not a string")
	}

	return lib.EnsureTrailingNewline(xcCert), nil
}

// SupportsCrossSigning implements Provider
func (v *VaultProvider) SupportsCrossSigning() (bool, error) {
	return true, nil
}

// Cleanup unmounts the configured intermediate PKI backend. It is safe to
// remove it and make it again for small config changes. The leaf certs include
// the intermediate certs, so a CA change has no cost.
func (v *VaultProvider) Cleanup(providerTypeChange bool, otherConfig map[string]interface{}) error {
	v.Stop()

	if !providerTypeChange {
		newConfig, err := ParseVaultCAConfig(otherConfig)
		if err != nil {
			return err
		}

		// if the intermediate PKI path stays the same, do not delete it. The
		// new provider calls Cleanup after it starts
		if newConfig.IntermediatePKIPath == v.config.IntermediatePKIPath {
			return nil
		}
	}

	err := v.unmountNamespaced(v.config.IntermediatePKINamespace, v.config.IntermediatePKIPath)
	if errors.Is(err, ErrBackendNotMounted) || errors.Is(err, ErrBackendNotInitialized) {
		// ignore these errors if the start did not finish before
		return nil
	}
	return err
}

// Stop shuts down the token renew goroutine.
func (v *VaultProvider) Stop() {
	v.stopWatcher()
}

// mountNamespaced mounts a backend at the raw path in the namespace.
func (v *VaultProvider) mountNamespaced(namespace, path string, mountInfo *vaultapi.MountInput) error {
	return v.client.WithNamespace(v.getNamespace(namespace)).Sys().Mount(path, mountInfo)
}

func (v *VaultProvider) tuneMountNamespaced(namespace, path string, mountConfig *vaultapi.MountConfigInput) error {
	return v.client.WithNamespace(v.getNamespace(namespace)).Sys().TuneMount(path, *mountConfig)
}

func (v *VaultProvider) unmountNamespaced(namespace, path string) error {
	return v.client.WithNamespace(v.getNamespace(namespace)).Sys().Unmount(path)
}

func (v *VaultProvider) readNamespaced(namespace, resource string) (*vaultapi.Secret, error) {
	return v.client.WithNamespace(v.getNamespace(namespace)).Logical().Read(resource)
}

func (v *VaultProvider) writeNamespaced(namespace, resource string, data map[string]interface{}) (*vaultapi.Secret, error) {
	return v.client.WithNamespace(v.getNamespace(namespace)).Logical().Write(resource, data)
}

func (v *VaultProvider) deleteNamespaced(namespace, resource string) (*vaultapi.Secret, error) {
	return v.client.WithNamespace(v.getNamespace(namespace)).Logical().Delete(resource)
}

func (v *VaultProvider) getNamespace(namespace string) string {
	if namespace != "" {
		return namespace
	}
	return v.baseNamespace
}

// autotidyIssuers sets the auto-tidy of Vault to remove expired issuers.
// It returns true when it succeeds, for the tests (we cannot check the
// setting later). When it fails, it logs the cause at info level and
// returns the log message, also for the tests.
func (v *VaultProvider) autotidyIssuers(path string) (tidySet bool, errStr string) {
	s, err := v.client.Logical().Write(path+"/config/auto-tidy",
		map[string]interface{}{
			"enabled":              true,
			"tidy_expired_issuers": true,
		})
	if err != nil {
		errStr = err.Error()
		switch {
		case strings.Contains(errStr, "404"):
			errStr = "vault versions < 1.12 don't support auto-tidy"
		case strings.Contains(errStr, "400"):
			errStr = "vault versions < 1.13 don't support the tidy_expired_issuers field"
		case strings.Contains(errStr, "403"):
			errStr = "permission denied on auto-tidy path in vault"
		}
		v.logger.Info("Unable to enable Vault's auto-tidy feature for expired issuers", "reason", errStr, "path", path)
	}
	// return values for tests
	if s != nil {
		if tei, ok := s.Data["tidy_expired_issuers"].(bool); ok {
			tidySet = tei
		}
	}
	return tidySet, errStr
}

// ParseVaultCAConfig parses and validates the Vault CA provider configuration.
func ParseVaultCAConfig(raw map[string]interface{}) (*structs.VaultCAProviderConfig, error) {
	config := structs.VaultCAProviderConfig{
		CommonCAProviderConfig: defaultCommonConfig(),
	}

	decodeConf := &mapstructure.DecoderConfig{
		DecodeHook: mapstructure.ComposeDecodeHookFunc(
			structs.ParseDurationFunc(),
			decode.HookTranslateKeys,
		),
		Result:           &config,
		WeaklyTypedInput: true,
	}

	decoder, err := mapstructure.NewDecoder(decodeConf)
	if err != nil {
		return nil, err
	}

	err = decoder.Decode(raw)
	if err != nil {
		return nil, fmt.Errorf("error decoding config: %w", err)
	}

	if config.Token == "" && config.AuthMethod == nil {
		return nil, fmt.Errorf("must provide a Vault token or configure a Vault auth method")
	}

	if config.Token != "" && config.AuthMethod != nil {
		return nil, fmt.Errorf("only one of Vault token or Vault auth method can be provided, but not both")
	}

	if config.RootPKIPath == "" {
		return nil, fmt.Errorf("must provide a valid path to a root PKI backend")
	}
	if !strings.HasSuffix(config.RootPKIPath, "/") {
		config.RootPKIPath += "/"
	}

	if config.IntermediatePKIPath == "" {
		return nil, fmt.Errorf("must provide a valid path for the intermediate PKI backend")
	}
	if !strings.HasSuffix(config.IntermediatePKIPath, "/") {
		config.IntermediatePKIPath += "/"
	}

	err = config.Validate()
	if err != nil {
		return nil, err
	}

	return &config, nil
}

func vaultLogin(ctx context.Context, client *vaultapi.Client, authMethod *structs.VaultAuthMethod, authFileDirs []string) (*vaultapi.Secret, error) {
	if err := checkVaultAuthFiles(authMethod, authFileDirs); err != nil {
		return nil, err
	}
	vaultAuth, err := configureVaultAuthMethod(authMethod)
	if err != nil {
		return nil, err
	}

	resp, err := vaultAuth.Login(ctx, client)
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.Auth == nil || resp.Auth.ClientToken == "" {
		return nil, fmt.Errorf("login response did not return client token")
	}

	return resp, nil
}

// Note: the parameters (Params) of authMethod come from a free-form map
// in the configuration. The user can put fixed values there that go directly
// to the `auth/*/login` endpoint. The login code of each auth method
// must accept two cases:
// - The legacy case (we must deprecate it), where the user gives
// fixed login values directly (for example a `jwt` string)
// - The case where the user gives the configuration options of the
// auth methods of the vault agent.
func configureVaultAuthMethod(authMethod *structs.VaultAuthMethod) (VaultAuthenticator, error) {
	if authMethod.MountPath == "" {
		authMethod.MountPath = authMethod.Type
	}

	loginPath := ""
	switch authMethod.Type {
	case VaultAuthMethodTypeAWS:
		return NewAWSAuthClient(authMethod), nil
	case VaultAuthMethodTypeAzure:
		return NewAzureAuthClient(authMethod)
	case VaultAuthMethodTypeGCP:
		return NewGCPAuthClient(authMethod)
	case VaultAuthMethodTypeJWT:
		return NewJwtAuthClient(authMethod)
	case VaultAuthMethodTypeAppRole:
		return NewAppRoleAuthClient(authMethod)
	case VaultAuthMethodTypeKubernetes:
		return NewK8sAuthClient(authMethod)
	// These auth methods require a username for the login API path.
	case VaultAuthMethodTypeLDAP, VaultAuthMethodTypeUserpass, VaultAuthMethodTypeOkta, VaultAuthMethodTypeRadius:
		// Get username from the params.
		if username, ok := authMethod.Params["username"]; ok {
			loginPath = fmt.Sprintf("auth/%s/login/%s", authMethod.MountPath, username)
		} else {
			return nil, fmt.Errorf("failed to get 'username' from auth method params")
		}
		return NewVaultAPIAuthClient(authMethod, loginPath), nil
	// This auth method requires a role for the login API path.
	case VaultAuthMethodTypeOCI:
		if role, ok := authMethod.Params["role"]; ok {
			loginPath = fmt.Sprintf("auth/%s/login/%s", authMethod.MountPath, role)
		} else {
			return nil, fmt.Errorf("failed to get 'role' from auth method params")
		}
		return NewVaultAPIAuthClient(authMethod, loginPath), nil
	case VaultAuthMethodTypeToken:
		return nil, fmt.Errorf("'token' auth method is not supported via auth method configuration; " +
			"please provide the token with the 'token' parameter in the CA configuration")
	// The rest of the auth methods use auth/<auth method path> login API path.
	case VaultAuthMethodTypeCloudFoundry,
		VaultAuthMethodTypeGitHub,
		VaultAuthMethodTypeKerberos,
		VaultAuthMethodTypeTLS:
		return NewVaultAPIAuthClient(authMethod, loginPath), nil
	default:
		return nil, fmt.Errorf("auth method %q is not supported", authMethod.Type)
	}
}
