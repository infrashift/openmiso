// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acmpca"
	pcatypes "github.com/aws/aws-sdk-go-v2/service/acmpca/types"
	"github.com/infrashift/openmiso/logging"
	"github.com/stretchr/testify/require"
)

// fakePCA gives scripted answers to the PCA calls. Each list gives one answer
// for each call, in sequence. The last answer repeats.
type fakePCA struct {
	pcaClient // nil: a call that a test does not script stops the test

	describe []fakeDescribe
	issue    []fakeIssue
	getCert  []fakeGetCert
}

type fakeDescribe struct {
	out *acmpca.DescribeCertificateAuthorityOutput
	err error
}

type fakeIssue struct {
	out *acmpca.IssueCertificateOutput
	err error
}

type fakeGetCert struct {
	out *acmpca.GetCertificateOutput
	err error
}

func next[T any](list *[]T) T {
	v := (*list)[0]
	if len(*list) > 1 {
		*list = (*list)[1:]
	}
	return v
}

func (f *fakePCA) CreateCertificateAuthority(context.Context, *acmpca.CreateCertificateAuthorityInput) (*acmpca.CreateCertificateAuthorityOutput, error) {
	return &acmpca.CreateCertificateAuthorityOutput{CertificateAuthorityArn: aws.String("arn:new")}, nil
}

func (f *fakePCA) DescribeCertificateAuthority(context.Context, *acmpca.DescribeCertificateAuthorityInput) (*acmpca.DescribeCertificateAuthorityOutput, error) {
	d := next(&f.describe)
	return d.out, d.err
}

func (f *fakePCA) IssueCertificate(context.Context, *acmpca.IssueCertificateInput) (*acmpca.IssueCertificateOutput, error) {
	i := next(&f.issue)
	return i.out, i.err
}

func (f *fakePCA) GetCertificate(context.Context, *acmpca.GetCertificateInput) (*acmpca.GetCertificateOutput, error) {
	g := next(&f.getCert)
	return g.out, g.err
}

func inProgress() error {
	return &pcatypes.RequestInProgressException{Message: aws.String("busy")}
}

func describeStatus(status pcatypes.CertificateAuthorityStatus) fakeDescribe {
	return fakeDescribe{out: &acmpca.DescribeCertificateAuthorityOutput{
		CertificateAuthority: &pcatypes.CertificateAuthority{Status: status},
	}}
}

func newFakeAWSProvider(t *testing.T, fake *fakePCA, primary bool) *AWSProvider {
	t.Helper()
	config, err := ParseAWSCAConfig(map[string]interface{}{})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	p := NewAWSProvider(logging.NewDiscard())
	p.configure(ctx, cancel, config, &ProviderConfig{IsPrimary: primary, ClusterID: "cluster", Datacenter: "dc1"}, fake)
	return p
}

// TestAWSProvider_CreatePCAInProgress checks the wait for a new PCA. The old
// code used the nil output of a call that returned "in progress".
func TestAWSProvider_CreatePCAInProgress(t *testing.T) {
	fake := &fakePCA{describe: []fakeDescribe{
		{err: inProgress()},
		{err: inProgress()},
		describeStatus(pcatypes.CertificateAuthorityStatusPendingCertificate),
	}}
	p := newFakeAWSProvider(t, fake, false)

	require.NoError(t, p.createPCA())
	require.Equal(t, "arn:new", p.arn)
}

// TestAWSProvider_SignInProgress checks the wait for a new certificate.
func TestAWSProvider_SignInProgress(t *testing.T) {
	fake := &fakePCA{
		issue: []fakeIssue{{out: &acmpca.IssueCertificateOutput{CertificateArn: aws.String("arn:cert")}}},
		getCert: []fakeGetCert{
			{err: inProgress()},
			{out: &acmpca.GetCertificateOutput{Certificate: aws.String("CERT")}},
		},
	}
	p := newFakeAWSProvider(t, fake, true)
	p.arn = "arn:ca"

	pem, err := p.signCSR("CSR", LeafTemplateARN, p.config.LeafCertTTL)
	require.NoError(t, err)
	require.Equal(t, "CERT\n", pem)
}

func TestAWSProvider_SignRateLimited(t *testing.T) {
	fake := &fakePCA{issue: []fakeIssue{
		{err: &pcatypes.LimitExceededException{Message: aws.String("slow down")}},
	}}
	p := newFakeAWSProvider(t, fake, true)
	p.arn = "arn:ca"

	_, err := p.signCSR("CSR", LeafTemplateARN, p.config.LeafCertTTL)
	require.ErrorIs(t, err, ErrRateLimited)
}

// TestAWSProvider_DescribeNoCA checks that a response with no CA gives an
// error and not a panic.
func TestAWSProvider_DescribeNoCA(t *testing.T) {
	fake := &fakePCA{describe: []fakeDescribe{{out: &acmpca.DescribeCertificateAuthorityOutput{}}}}
	p := newFakeAWSProvider(t, fake, true)
	p.arn = "arn:existing"

	err := p.ensureCA()
	require.ErrorContains(t, err, "no certificate authority")
}

func TestAWSProvider_DescribeDisabled(t *testing.T) {
	fake := &fakePCA{describe: []fakeDescribe{describeStatus(pcatypes.CertificateAuthorityStatusDisabled)}}
	p := newFakeAWSProvider(t, fake, true)
	p.arn = "arn:existing"

	err := p.ensureCA()
	require.ErrorContains(t, err, "the configured PCA is not active: status is DISABLED")
}
