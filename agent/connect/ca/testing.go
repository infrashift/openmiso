// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-uuid"
	testing "github.com/infrashift/openmiso/lib/testinf"
	vaultapi "github.com/openbao/openbao/api/v2"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/sdk/freeport"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
)

// KeyTestCases is a list of the important CA key types for the signing tests.
// Now the leaf keys are always EC P256, but a CA can be EC (any NIST curve) or
// RSA (2048, 4096). Providers must do all signing operations with the two
// types:
//   - Sign must sign an EC P256 leaf with all these types of CA key
//   - CrossSignCA must sign all these types of new CA key with all
//     these types of old CA key.
//   - SignIntermediate must sign all the types of secondary
//     intermediate CA key with all these types of primary CA key
func KeyTestCases() []KeyTestCase {
	return []KeyTestCase{
		{
			Desc:    "Default Key Type (EC 256)",
			KeyType: connect.DefaultPrivateKeyType,
			KeyBits: connect.DefaultPrivateKeyBits,
		},
		{
			Desc:    "RSA 2048",
			KeyType: "rsa",
			KeyBits: 2048,
		},
	}
}

// KeyTestCase is one CA key type of the signing tests.
type KeyTestCase struct {
	Desc    string
	KeyType string
	KeyBits int
}

// SigningKeyTypes is a struct with params for tests that sign one CA CSR with
// another CA key.
type SigningKeyTypes struct {
	Desc           string
	SigningKeyType string
	SigningKeyBits int
	CSRKeyType     string
	CSRKeyBits     int
}

// SigningKeyTypeCases returns the cross-product of the important CA key types
// that the providers support. The CA signing table tests (CrossSignCA and
// SignIntermediate) use it.
func SigningKeyTypeCases() []SigningKeyTypes {
	keyCases := KeyTestCases()
	cases := make([]SigningKeyTypes, 0, len(keyCases)*len(keyCases))
	for _, outer := range keyCases {
		for _, inner := range keyCases {
			cases = append(cases, SigningKeyTypes{
				Desc: fmt.Sprintf("%s-%d signing %s-%d", outer.KeyType, outer.KeyBits,
					inner.KeyType, inner.KeyBits),
				SigningKeyType: outer.KeyType,
				SigningKeyBits: outer.KeyBits,
				CSRKeyType:     inner.KeyType,
				CSRKeyBits:     inner.KeyBits,
			})
		}
	}
	return cases
}

// TestConsulProvider makes a new ConsulProvider with a stub Logger, so that
// the log calls do not panic.
func TestConsulProvider(_ testing.T, d ConsulProviderStateDelegate) *ConsulProvider {
	logger := hclog.New(&hclog.LoggerOptions{Output: io.Discard})
	provider := &ConsulProvider{Delegate: d, logger: logger}
	return provider
}

// testServerBinary returns the name of the OpenBao server binary of the
// tests. MISO_TEST_BAO_BINARY can give another name or path.
func testServerBinary() string {
	if name := os.Getenv("MISO_TEST_BAO_BINARY"); name != "" {
		return name
	}
	return "bao"
}

// SkipIfVaultNotPresent skips the test if the OpenBao server binary is not on
// the PATH. The vault CA provider works with OpenBao (ADR-0017).
func SkipIfVaultNotPresent(t testing.T) {
	// Prevent tests that never run in CI.
	// This part of the name must match the pattern of the
	// test-connect-ca-providers CI job.
	if !strings.Contains(t.Name(), "Vault") {
		t.Fatalf("test name must contain Vault, otherwise CI will never run it")
	}

	path, err := exec.LookPath(testServerBinary())
	if err != nil || path == "" {
		t.Skipf("%q not found on $PATH - run 'zmake tools-install' to run this test", testServerBinary())
	}
}

// NewTestVaultServer starts an OpenBao dev server for a test. The test cleanup
// stops it.
func NewTestVaultServer(t testing.T) *TestVaultServer {
	vaultBinaryName := testServerBinary()
	path, err := exec.LookPath(vaultBinaryName)
	if err != nil || path == "" {
		t.Fatalf("%q not found on $PATH", vaultBinaryName)
	}

	ports := freeport.GetN(t, 2)
	var (
		clientAddr  = fmt.Sprintf("127.0.0.1:%d", ports[0])
		clusterAddr = fmt.Sprintf("127.0.0.1:%d", ports[1])
	)

	const token = "root"

	client, err := vaultapi.NewClient(&vaultapi.Config{
		Address: "http://" + clientAddr,
	})
	require.NoError(t, err)
	client.SetToken(token)

	args := []string{
		"server",
		"-dev",
		"-dev-root-token-id",
		token,
		"-dev-listen-address",
		clientAddr,
		"-address",
		clusterAddr,
		// We give '-dev-no-store-token', so that more than one vault cannot
		// interact and fail like this:
		//
		//   Error initializing Dev mode: rename /.vault-token.tmp /.vault-token: no such file or directory
		//
		"-dev-no-store-token",
	}

	cmd := exec.Command(vaultBinaryName, args...) //nolint:gosec,noctx // G204: the test server binary comes from the test environment. The test cleanup stops it.
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	require.NoError(t, cmd.Start())

	testVault := &TestVaultServer{
		RootToken: token,
		Addr:      "http://" + clientAddr,
		cmd:       cmd,
		client:    client,
	}
	t.Cleanup(func() {
		if err := testVault.Stop(); err != nil {
			t.Logf("failed to stop vault server: %v", err)
		}
	})

	testVault.WaitUntilReady(t)

	return testVault
}

// TestVaultServer is an OpenBao dev server for a test.
type TestVaultServer struct {
	RootToken string
	Addr      string
	cmd       *exec.Cmd
	client    *vaultapi.Client
}

// printedVaultVersion prints the server version one time for each test process.
//
// semscope: allow(NASA-P10-06) the tests print the server version one time for each process
var printedVaultVersion sync.Once //nolint:gochecknoglobals // The tests print the server version one time for each process.

// Client returns the API client of the server, with the root token.
func (v *TestVaultServer) Client() *vaultapi.Client {
	return v.client
}

// WaitUntilReady waits until the server is ready and not sealed.
func (v *TestVaultServer) WaitUntilReady(t testing.T) {
	var version string
	retry.Run(t, func(r *retry.R) {
		resp, err := v.client.Sys().Health()
		if err != nil {
			r.Fatalf("err: %v", err)
		}
		if !resp.Initialized {
			r.Fatalf("vault server is not initialized")
		}
		if resp.Sealed {
			r.Fatalf("vault server is sealed")
		}
		version = resp.Version
	})
	printedVaultVersion.Do(func() {
		fmt.Fprintf(os.Stderr, "[INFO] agent/connect/ca: testing with OpenBao server version: %s\n", version)
	})
}

// Stop stops the server process and waits until it exits.
func (v *TestVaultServer) Stop() error {
	// There was no process
	if v.cmd == nil {
		return nil
	}

	if v.cmd.Process != nil {
		if err := v.cmd.Process.Signal(os.Interrupt); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return fmt.Errorf("failed to kill vault server: %w", err)
		}
	}

	// wait until the process stops, so that all platforms can delete
	// the data dir.
	if err := v.cmd.Wait(); err != nil {
		if strings.Contains(err.Error(), "exec: Wait was already called") {
			return nil
		}
		return err
	}
	return nil
}

func requireTrailingNewline(t testing.T, leafPEM string) {
	t.Helper()
	if leafPEM == "" {
		t.Fatalf("cert is empty")
	}
	if rune(leafPEM[len(leafPEM)-1]) != '\n' {
		t.Fatalf("cert does not end with a new line")
	}
}

// VaultTokenAttributes selects the policy of a test Vault token. The zero
// value has no privileges.
type VaultTokenAttributes struct {
	RootPath, IntermediatePath string

	ConsulManaged bool
	VaultManaged  bool
	WithSudo      bool

	CustomRules string
}

// DisplayName returns the name of the token privilege.
func (a *VaultTokenAttributes) DisplayName() string {
	switch {
	case a == nil:
		return "unprivileged"
	case a.CustomRules != "":
		return "custom"
	case a.ConsulManaged:
		return "consul-managed"
	case a.VaultManaged:
		return "vault-managed"
	default:
		return "unprivileged"
	}
}

// Rules returns the policy rules of the token.
func (a *VaultTokenAttributes) Rules(t testing.T) string {
	switch {
	case a == nil:
		return ""

	case a.CustomRules != "":
		return a.CustomRules

	case a.RootPath == "":
		t.Fatal("missing required RootPath")
		return "" // dead code

	case a.IntermediatePath == "":
		t.Fatal("missing required IntermediatePath")
		return "" // dead code

	case a.ConsulManaged:
		return consulManagedRules(a.RootPath, a.IntermediatePath, a.WithSudo)

	case a.VaultManaged:
		// Vault-managed PKI root.
		t.Fatal("TODO: implement this and use it in tests")
		return ""

	default:
		// zero value
		return ""
	}
}

// consulManagedRules returns the policy rules of a token for PKI mounts that
// the server manages.
func consulManagedRules(rootPath, intermediatePath string, withSudo bool) string {
	rules := fmt.Sprintf(`
path "sys/mounts" {
  capabilities = [ "read" ]
}

path "sys/mounts/%[1]s" {
  capabilities = [ "create", "read", "update", "delete", "list" ]
}

path "sys/mounts/%[2]s" {
  capabilities = [ "create", "read", "update", "delete", "list" ]
}

# Needed for OpenMiso 1.11+
path "sys/mounts/%[2]s/tune" {
  capabilities = [ "update" ]
}

# vault token renewal
path "auth/token/renew-self" {
  capabilities = [ "update" ]
}
path "auth/token/lookup-self" {
  capabilities = [ "read" ]
}

path "%[1]s/*" {
  capabilities = [ "create", "read", "update", "delete", "list" ]
}

path "%[2]s/*" {
  capabilities = [ "create", "read", "update", "delete", "list" ]
}
`, rootPath, intermediatePath)

	if withSudo {
		rules += fmt.Sprintf(`

path "%[1]s/root/sign-self-issued" {
  capabilities = [ "sudo", "update" ]
}
`, rootPath)
	}
	return rules
}

// CreateVaultTokenWithAttrs makes a Vault token with the policy of attr.
func CreateVaultTokenWithAttrs(t testing.T, client *vaultapi.Client, attr *VaultTokenAttributes) string {
	policyName, err := uuid.GenerateUUID()
	require.NoError(t, err)

	rules := attr.Rules(t)

	return createVaultTokenAndPolicy(t, client, policyName, rules)
}

func createVaultTokenAndPolicy(t testing.T, client *vaultapi.Client, policyName, policyRules string) string {
	require.NoError(t, client.Sys().PutPolicy(policyName, policyRules))

	renew := true
	tok, err := client.Auth().Token().Create(&vaultapi.TokenCreateRequest{
		Policies:  []string{policyName},
		Renewable: &renew,
	})
	require.NoError(t, err)
	return tok.Auth.ClientToken
}
