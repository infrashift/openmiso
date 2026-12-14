// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acmpca"
	pcatypes "github.com/aws/aws-sdk-go-v2/service/acmpca/types"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
)

// skipIfAWSNotConfigured skips the test unless ENABLE_AWS_PCA_TESTS=true.
//
// CI does not run these tests. When you change the AWS provider, run these
// tests locally. The tests use the credentials that the AWS SDK finds. See
// https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/configure-gosdk.html
// for a list of options.
func skipIfAWSNotConfigured(t *testing.T) {
	enabled := os.Getenv("ENABLE_AWS_PCA_TESTS")
	ok, err := strconv.ParseBool(enabled)
	if err != nil || !ok {
		t.Skip("Skipping because AWS tests are not enabled")
	}
}

func TestAWSBootstrapAndSignPrimary(t *testing.T) {
	// Note: not parallel, because AWS limits the number of CAs. If all of these
	// tests run at the same time, they can go above that limit.
	skipIfAWSNotConfigured(t)

	for _, tc := range KeyTestCases() {
		t.Run(tc.Desc, func(t *testing.T) {
			cfg := map[string]interface{}{
				"PrivateKeyType": tc.KeyType,
				"PrivateKeyBits": tc.KeyBits,
				"RootCertTTL":    "8761h",
			}
			provider := testAWSProvider(t, testProviderConfigPrimary(t, cfg))
			cleanupAWSProvider(t, provider)

			rootPEM, err := provider.GenerateCAChain()
			require.NoError(t, err)

			// Make sure that they use the correct key type
			rootCert, err := connect.ParseCert(rootPEM)
			require.NoError(t, err)

			keyType, keyBits, err := connect.KeyInfoFromCert(rootCert)
			require.NoError(t, err)
			require.Equal(t, tc.KeyType, keyType)
			require.Equal(t, tc.KeyBits, keyBits)

			// Make sure that the root cert TTL is near the configured value. We
			// calculate it as we do for the TTL that we send to the AWS client
			expectedTime := time.Now().AddDate(0, 0, int(8761*60*time.Minute/day)).UTC()
			require.WithinDuration(t, expectedTime, rootCert.NotAfter, 10*time.Minute, "expected parsed cert ttl to be the same as the value configured")

			// Sign a leaf with it
			testSignAndValidate(t, provider, rootPEM, nil)
		})
	}

	t.Run("Test default root ttl for aws ca provider", func(t *testing.T) {
		provider := testAWSProvider(t, testProviderConfigPrimary(t, nil))
		cleanupAWSProvider(t, provider)

		rootPEM, err := provider.GenerateCAChain()
		require.NoError(t, err)

		// Make sure that they use the correct key type
		rootCert, err := connect.ParseCert(rootPEM)
		require.NoError(t, err)

		// Make sure that the root cert TTL is near the configured value. We
		// calculate it as we do for the TTL that we send to the AWS client
		expectedTime := time.Now().AddDate(0, 0, int(87600*60*time.Minute/day)).UTC()
		require.WithinDuration(t, expectedTime, rootCert.NotAfter, 10*time.Minute, "expected parsed cert ttl to be the same as the value configured")
	})
}

func testSignAndValidate(t *testing.T, p Provider, rootPEM string, intermediatePEMs []string) {
	csrPEM, _ := connect.TestCSR(t, connect.TestSpiffeIDService(t, "testsvc"))
	csr, err := connect.ParseCSR(csrPEM)
	require.NoError(t, err)

	leafPEM, err := p.Sign(csr)
	require.NoError(t, err)

	err = connect.ValidateLeaf(rootPEM, leafPEM, intermediatePEMs)
	require.NoError(t, err)
	requireTrailingNewline(t, leafPEM)
}

func TestAWSBootstrapAndSignSecondary(t *testing.T) {
	// Note: not parallel, because AWS limits the number of CAs. If all of these
	// tests run at the same time, they can go above that limit.
	skipIfAWSNotConfigured(t)

	p1 := testAWSProvider(t, testProviderConfigPrimary(t, nil))
	cleanupAWSProvider(t, p1)
	rootPEM, err := p1.GenerateCAChain()
	require.NoError(t, err)

	p2 := testAWSProvider(t, testProviderConfigSecondary(t, nil))
	cleanupAWSProvider(t, p2)

	testSignIntermediateCrossDC(t, p1, p2)

	// Fetch intermediate from s2 now for later comparison
	intPEM, err := p2.ActiveLeafSigningCert()
	require.NoError(t, err)

	// Capture the state of the providers we've setup
	p1State, err := p1.State()
	require.NoError(t, err)
	p2State, err := p2.State()
	require.NoError(t, err)

	// TEST LOAD FROM PREVIOUS STATE
	{
		// Make new providers from the state of the first ones. This is the same as
		// a leader change in the two DCs
		t.Log("Restarting Providers with State")

		// Create new provider instances
		cfg1 := testProviderConfigPrimary(t, nil)
		cfg1.State = p1State
		p1 = testAWSProvider(t, cfg1)
		newRootPEM, rootErr := p1.GenerateCAChain()
		require.NoError(t, rootErr)

		cfg2 := testProviderConfigPrimary(t, nil)
		cfg2.State = p2State
		p2 = testAWSProvider(t, cfg2)
		// Call ActiveLeafSigningCert as the leader does, to load from the PCA
		newIntPEM, intErr := p2.ActiveLeafSigningCert()
		require.NoError(t, intErr)

		// The root cert must stay the same
		require.Equal(t, rootPEM, newRootPEM)

		// The secondary intermediate cert must stay the same
		require.Equal(t, rootPEM, newRootPEM)
		require.Equal(t, intPEM, newIntPEM)

		// The two providers must sign leafs again
		testSignAndValidate(t, p1, rootPEM, nil)
		testSignAndValidate(t, p2, rootPEM, []string{intPEM})
	}

	// The CAs exist now, so test the case where the user gives the CAs.
	{
		t.Log("Starting up Providers with ExistingARNs")

		// Create new provider instances with config
		cfg1 := testProviderConfigPrimary(t, map[string]interface{}{
			"ExistingARN": p1State[AWSStateCAARNKey],
		})
		p1 = testAWSProvider(t, cfg1)
		newRootPEM, rootErr := p1.GenerateCAChain()
		require.NoError(t, rootErr)

		cfg2 := testProviderConfigPrimary(t, map[string]interface{}{
			"ExistingARN": p2State[AWSStateCAARNKey],
		})
		cfg1.RawConfig["ExistingARN"] = p2State[AWSStateCAARNKey]
		p2 = testAWSProvider(t, cfg2)
		// Call ActiveLeafSigningCert as the leader does, to load from the PCA
		newIntPEM, intErr := p2.ActiveLeafSigningCert()
		require.NoError(t, intErr)

		// The root cert must stay the same
		require.Equal(t, rootPEM, newRootPEM)

		// The secondary intermediate cert must stay the same
		require.Equal(t, rootPEM, newRootPEM)
		require.Equal(t, intPEM, newIntPEM)

		// The two providers must sign leafs again
		testSignAndValidate(t, p1, rootPEM, nil)
		testSignAndValidate(t, p2, rootPEM, []string{intPEM})
	}

	// Make sure that SetIntermediate() returns certs that end with a new line
	{

		// "Set" the root and intermediate certs without a new line at the end
		newIntPEM := strings.TrimSuffix(intPEM, "\n")
		newRootPEM := strings.TrimSuffix(rootPEM, "\n")

		cfg2 := testProviderConfigSecondary(t, map[string]interface{}{
			"ExistingARN": p2State[AWSStateCAARNKey],
		})
		p2 = testAWSProvider(t, cfg2)
		require.NoError(t, p2.SetIntermediate(newIntPEM, newRootPEM, ""))

		newRootPEM, err = p1.GenerateCAChain()
		require.NoError(t, err)
		newIntPEM, err = p2.ActiveLeafSigningCert()
		require.NoError(t, err)

		require.Equal(t, rootPEM, newRootPEM)
		require.Equal(t, intPEM, newIntPEM)
	}
}

func TestAWSBootstrapAndSignSecondaryConsul(t *testing.T) {
	// Note: not parallel, because AWS limits the number of CAs. If all of these
	// tests run at the same time, they can go above that limit.
	skipIfAWSNotConfigured(t)

	t.Run("pri=consul,sec=aws", func(t *testing.T) {
		conf := testConsulCAConfig()
		delegate := newMockDelegate(t, conf)
		p1 := TestConsulProvider(t, delegate)
		cfg := testProviderConfig(conf)
		require.NoError(t, p1.Configure(cfg))
		_, err := p1.GenerateCAChain()
		require.NoError(t, err)

		p2 := testAWSProvider(t, testProviderConfigSecondary(t, nil))
		cleanupAWSProvider(t, p2)

		testSignIntermediateCrossDC(t, p1, p2)
	})

	t.Run("pri=aws,sec=consul", func(t *testing.T) {
		p1 := testAWSProvider(t, testProviderConfigPrimary(t, nil))
		cleanupAWSProvider(t, p1)

		_, err := p1.GenerateCAChain()
		require.NoError(t, err)

		conf := testConsulCAConfig()
		delegate := newMockDelegate(t, conf)
		p2 := TestConsulProvider(t, delegate)
		cfg := testProviderConfig(conf)
		cfg.IsPrimary = false
		cfg.Datacenter = "dc2"
		require.NoError(t, p2.Configure(cfg))

		testSignIntermediateCrossDC(t, p1, p2)
	})
}

func TestAWSNoCrossSigning(t *testing.T) {
	skipIfAWSNotConfigured(t)

	p1 := testAWSProvider(t, testProviderConfigPrimary(t, nil))
	cleanupAWSProvider(t, p1)
	// Do not make a PCA. That is slow, and this test does not need it

	ok, err := p1.SupportsCrossSigning()
	require.NoError(t, err)
	require.False(t, ok)

	// A cross sign of a CA must fail with a clear error
	ca := connect.TestCA(t, nil)

	caCert, err := connect.ParseCert(ca.RootCert)
	require.NoError(t, err)
	_, err = p1.CrossSignCA(caCert)
	require.Error(t, err)
	require.Contains(t, err.Error(), "not implemented")
}

func TestAWSProvider_Cleanup(t *testing.T) {
	// Note: not parallel, because AWS limits the number of CAs. If all of these
	// tests run at the same time, they can go above that limit.
	skipIfAWSNotConfigured(t)

	describeCA := func(t *testing.T, provider *AWSProvider) (bool, error) {
		t.Helper()
		state, err := provider.State()
		require.NoError(t, err)

		// Load from the resource.
		input := &acmpca.DescribeCertificateAuthorityInput{
			CertificateAuthorityArn: aws.String(state[AWSStateCAARNKey]),
		}
		output, err := provider.client.DescribeCertificateAuthority(context.Background(), input)
		if err != nil {
			return false, err
		}
		require.NotNil(t, output)
		require.NotNil(t, output.CertificateAuthority)
		return output.CertificateAuthority.Status == pcatypes.CertificateAuthorityStatusDeleted, nil
	}

	requirePCADeleted := func(t *testing.T, provider *AWSProvider) {
		t.Helper()
		deleted, err := describeCA(t, provider)
		require.True(t, err != nil || deleted, "The AWS PCA instance has not been deleted")
	}

	requirePCANotDeleted := func(t *testing.T, provider *AWSProvider) {
		t.Helper()
		deleted, err := describeCA(t, provider)
		require.NoError(t, err)
		require.False(t, deleted, "The AWS PCA instance should not have been deleted")
	}

	t.Run("provider-change", func(t *testing.T) {
		// make a provider with the default config. It makes the CA
		p1Conf := testProviderConfigPrimary(t, nil)
		p1 := testAWSProvider(t, p1Conf)
		_, err := p1.GenerateCAChain()
		require.NoError(t, err)

		t.Cleanup(func() {
			// This is a safety step for when the Cleanup routine of the
			// second provider does not delete the CA. Then the main
			// provider must delete it during Cleanup.
			if deleted, descErr := describeCA(t, p1); descErr == nil && deleted {
				logCleanupError(t, p1.Cleanup(false, p1Conf.RawConfig))
			} else {
				logCleanupError(t, p1.Cleanup(true, nil))
			}
		})

		// make sure that the CA exists
		requirePCANotDeleted(t, p1)

		state, err := p1.State()
		require.NoError(t, err)

		p2Conf := testProviderConfigPrimary(t, map[string]interface{}{
			"ExistingARN": state[AWSStateCAARNKey],
		})
		p2 := testAWSProvider(t, p2Conf)

		// a provider change must delete the CA
		require.NoError(t, p2.Cleanup(true, nil))

		requirePCADeleted(t, p1)
	})

	t.Run("arn-change", func(t *testing.T) {
		// make a provider with the default config. It makes the CA
		p1Conf := testProviderConfigPrimary(t, nil)
		p1 := testAWSProvider(t, p1Conf)
		_, err := p1.GenerateCAChain()
		require.NoError(t, err)

		t.Cleanup(func() {
			// This is a safety step for when the Cleanup routine of the
			// second provider does not delete the CA. Then the main
			// provider must delete it during Cleanup.
			if deleted, descErr := describeCA(t, p1); descErr == nil || deleted {
				logCleanupError(t, p1.Cleanup(false, p1Conf.RawConfig))
			} else {
				logCleanupError(t, p1.Cleanup(true, nil))
			}
		})

		// make sure that the CA exists
		requirePCANotDeleted(t, p1)

		state, err := p1.State()
		require.NoError(t, err)

		p2Conf := testProviderConfigPrimary(t, map[string]interface{}{
			"ExistingARN": state[AWSStateCAARNKey],
		})
		p2 := testAWSProvider(t, p2Conf)

		// a change of the ARN must delete the other CA
		p2ConfAltARN := testProviderConfigPrimary(t, map[string]interface{}{
			"ExistingARN": "doesnt-need-to-be-real",
		})
		require.NoError(t, p2.Cleanup(false, p2ConfAltARN.RawConfig))

		requirePCADeleted(t, p1)
	})

	t.Run("arn-not-changed", func(t *testing.T) {
		// make a provider with the default config. It makes the CA
		p1Conf := testProviderConfigPrimary(t, nil)
		p1 := testAWSProvider(t, p1Conf)
		_, err := p1.GenerateCAChain()
		require.NoError(t, err)

		t.Cleanup(func() {
			// the p2 provider must not remove the CA, so we must remove it
			// here
			logCleanupError(t, p1.Cleanup(true, nil))
		})

		// make sure that the CA exists
		requirePCANotDeleted(t, p1)

		state, err := p1.State()
		require.NoError(t, err)

		p2Conf := testProviderConfigPrimary(t, map[string]interface{}{
			"ExistingARN": state[AWSStateCAARNKey],
		})
		p2 := testAWSProvider(t, p2Conf)

		// the ARN stays the same, so the CA must stay
		require.NoError(t, p2.Cleanup(false, p2Conf.RawConfig))

		requirePCANotDeleted(t, p1)
	})
}

// cleanupAWSProvider stops the provider and deletes its PCA when the test
// ends.
func cleanupAWSProvider(t *testing.T, p *AWSProvider) {
	t.Helper()
	t.Cleanup(func() {
		logCleanupError(t, p.Cleanup(true, nil))
	})
}

// logCleanupError logs an error of a provider Cleanup.
func logCleanupError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Logf("failed to clean up the provider: %v", err)
	}
}

func testAWSProvider(t *testing.T, cfg ProviderConfig) *AWSProvider { //nolint:gocritic // hugeParam: Configure takes the config by value.
	p := NewAWSProvider(logging.ToSlog(testutil.Logger(t)))
	require.NoError(t, p.Configure(cfg))
	return p
}

func testProviderConfigPrimary(_ *testing.T, cfg map[string]interface{}) ProviderConfig {
	rawCfg := make(map[string]interface{})
	for k, v := range cfg {
		rawCfg[k] = v
	}
	rawCfg["DeleteOnExit"] = true
	return ProviderConfig{
		ClusterID:  connect.TestClusterID,
		Datacenter: "dc1",
		IsPrimary:  true,
		RawConfig:  rawCfg,
	}
}

func testProviderConfigSecondary(t *testing.T, cfg map[string]interface{}) ProviderConfig {
	c := testProviderConfigPrimary(t, cfg)
	c.IsPrimary = false
	c.Datacenter = "dc2"
	return c
}
