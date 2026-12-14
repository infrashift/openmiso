// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"context"
	"fmt"
	"os"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	iamauth "github.com/hashicorp/consul-awsauth"
	"github.com/hashicorp/go-cleanhttp"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

// awsIAMServerIDHeader is the header that the AWS auth method of OpenBao
// compares with the "iam_server_id_header_value" of its configuration.
const awsIAMServerIDHeader = "X-Vault-AWS-IAM-Server-ID"

// awsDefaultRegion is the region when the configuration and the environment
// do not give one.
const awsDefaultRegion = "us-east-1"

// NewAWSAuthClient returns a VaultAuthClient that logs in to OpenBao with the
// AWS auth method.
func NewAWSAuthClient(authMethod *structs.VaultAuthMethod) *VaultAuthClient {
	authClient := NewVaultAPIAuthClient(authMethod, "")

	// When the configuration has the fields of the login API, send them
	// without a change.
	keys := []string{
		"identity",                // EC2 identity
		"pkcs7",                   // EC2 PKCS7
		"iam_http_request_method", // IAM
	}
	if legacyCheck(authMethod.Params, keys...) {
		return authClient
	}

	// Else make the login data of the IAM type from the AWS credentials.
	lgd := &AWSLoginDataGenerator{}
	authClient.LoginDataGen = lgd.GenerateLoginData
	return authClient
}

// AWSLoginDataGenerator is a LoginDataGenerator for the IAM type of the AWS
// auth method.
type AWSLoginDataGenerator struct {
	// credentials replaces the credential chain. Only the tests set it.
	credentials aws.CredentialsProvider
}

// awsAuthConfig holds the AWS parameters of the auth method.
type awsAuthConfig struct {
	AccessKey            string
	SecretKey            string
	SessionToken         string
	STSEndpoint          string
	Region               string
	Filename             string
	Profile              string
	RoleARN              string
	RoleSessionName      string
	WebIdentityTokenFile string
	// MaxRetries is the maximum number of retries of an AWS request. A
	// negative value keeps the default of the SDK.
	MaxRetries int
	// HeaderValue is the value of the server ID header. Empty means no
	// header.
	HeaderValue string
}

// GenerateLoginData makes the login data of the IAM type: a signed STS
// GetCallerIdentity request.
func (g *AWSLoginDataGenerator) GenerateLoginData(authMethod *structs.VaultAuthMethod) (map[string]interface{}, error) {
	c, err := newAWSAuthConfig(authMethod.Params)
	if err != nil {
		return nil, fmt.Errorf("aws auth failed to create credential configuration: %w", err)
	}

	ctx := context.Background()
	cfg, err := g.awsConfig(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("aws auth failed to generate credential chain: %w", err)
	}

	loginData, err := iamauth.GenerateLoginData(&iamauth.LoginInput{
		Creds:               cfg.Credentials,
		Config:              &cfg,
		STSEndpoint:         c.STSEndpoint,
		STSRegion:           cfg.Region,
		Logger:              logging.NewHclogDiscard(),
		ServerIDHeaderValue: c.HeaderValue,
		ServerIDHeaderName:  awsIAMServerIDHeader,
	})
	if err != nil {
		return nil, fmt.Errorf("aws auth failed to generate login data: %w", err)
	}

	if role, ok := authMethod.Params["role"]; ok {
		loginData["role"] = role
	}
	return loginData, nil
}

// awsConfig returns the AWS configuration with the credential chain of the
// parameters.
func (g *AWSLoginDataGenerator) awsConfig(ctx context.Context, c *awsAuthConfig) (aws.Config, error) {
	if g.credentials != nil {
		return aws.Config{Region: c.Region, Credentials: g.credentials, HTTPClient: cleanhttp.DefaultClient()}, nil
	}

	// semscope: allow(NASA-P10-09) the AWS SDK takes its options as functions.
	opts := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithRegion(c.Region),
		awsconfig.WithHTTPClient(cleanhttp.DefaultClient()),
	}
	if c.AccessKey != "" {
		opts = append(opts, awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(c.AccessKey, c.SecretKey, c.SessionToken)))
	}
	if c.Filename != "" {
		opts = append(opts, awsconfig.WithSharedCredentialsFiles([]string{c.Filename}))
	}
	if c.Profile != "" {
		opts = append(opts, awsconfig.WithSharedConfigProfile(c.Profile))
	}
	if c.MaxRetries >= 0 {
		// The SDK counts the first try too.
		opts = append(opts, awsconfig.WithRetryMaxAttempts(c.MaxRetries+1))
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return aws.Config{}, err
	}
	if c.RoleARN == "" {
		return cfg, nil
	}

	// Assume the role with the credentials of the chain, or with the web
	// identity token file.
	stsClient := sts.NewFromConfig(cfg)
	if c.WebIdentityTokenFile != "" {
		cfg.Credentials = aws.NewCredentialsCache(stscreds.NewWebIdentityRoleProvider(
			stsClient, c.RoleARN, stscreds.IdentityTokenFile(c.WebIdentityTokenFile),
			func(o *stscreds.WebIdentityRoleOptions) { o.RoleSessionName = c.RoleSessionName }))
		return cfg, nil
	}
	cfg.Credentials = aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(
		stsClient, c.RoleARN,
		func(o *stscreds.AssumeRoleOptions) {
			if c.RoleSessionName != "" {
				o.RoleSessionName = c.RoleSessionName
			}
		}))
	return cfg, nil
}

// newAWSAuthConfig reads the AWS parameters of the auth method.
func newAWSAuthConfig(config map[string]interface{}) (*awsAuthConfig, error) {
	params, err := toMapStringString(config)
	if err != nil {
		return nil, fmt.Errorf("misconfiguration of AWS auth parameters: %w", err)
	}

	c := &awsAuthConfig{
		AccessKey:            params["access_key"],
		SecretKey:            params["secret_key"],
		SessionToken:         params["session_token"],
		STSEndpoint:          params["sts_endpoint"],
		Region:               params["region"],
		Filename:             params["filename"],
		Profile:              params["profile"],
		RoleARN:              params["role_arn"],
		RoleSessionName:      params["role_session_name"],
		WebIdentityTokenFile: params["web_identity_token_file"],
		HeaderValue:          params["header_value"],
		MaxRetries:           -1,
	}
	if v, ok := params["max_retries"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("misconfiguration of AWS auth parameters: max_retries must be a number of 0 or more, not %q", v)
		}
		c.MaxRetries = n
	}

	if c.Region == "" {
		c.Region = os.Getenv("AWS_REGION")
	}
	if c.Region == "" {
		c.Region = os.Getenv("AWS_DEFAULT_REGION")
	}
	if c.Region == "" {
		c.Region = awsDefaultRegion
	}
	return c, nil
}
