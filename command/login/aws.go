// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package login

import (
	"context"
	"encoding/json"
	"errors"
	"flag"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"

	iamauth "github.com/hashicorp/consul-awsauth"
	"github.com/infrashift/openmiso/agent/consul/authmethod/awsauth"
	"github.com/infrashift/openmiso/logging"
)

// AWSLogin holds the flags of the aws-iam auth method. It makes a bearer
// token from the AWS credentials.
type AWSLogin struct {
	autoBearerToken     bool
	includeEntity       bool
	stsEndpoint         string
	region              string
	serverIDHeaderValue string
	accessKeyID         string
	secretAccessKey     string
	sessionToken        string
}

func (a *AWSLogin) flags() *flag.FlagSet {
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.BoolVar(&a.autoBearerToken, "aws-auto-bearer-token", false,
		"Construct a bearer token and login to the AWS IAM auth method. This requires AWS credentials. "+
			"AWS credentials are automatically discovered from standard sources supported by the Go SDK for "+
			"AWS. Alternatively, explicit credentials can be passed using the -aws-access-key-id and "+
			"-aws-secret-access-key flags. [aws-iam only]")

	fs.BoolVar(&a.includeEntity, "aws-include-entity", false,
		"Include a signed request to get the IAM role or IAM user in the bearer token. [aws-iam only]")

	fs.StringVar(&a.stsEndpoint, "aws-sts-endpoint", "",
		"URL for AWS STS API calls. [aws-iam only]")

	fs.StringVar(&a.region, "aws-region", "",
		"Region for AWS API calls. If set, should match the region of -aws-sts-endpoint. "+
			"If not provided, the region will be discovered from standard sources, such as "+
			"the AWS_REGION environment variable. [aws-iam only]")

	fs.StringVar(&a.serverIDHeaderValue, "aws-server-id-header-value", "",
		"If set, an X-Miso-IAM-ServerID header is included in signed AWS API request(s) that form "+
			"the bearer token. This value must match the server-side configured value for the auth method "+
			"in order to login. This is optional and helps protect against replay attacks. [aws-iam only]")

	fs.StringVar(&a.accessKeyID, "aws-access-key-id", "",
		"AWS access key id to use. Requires -aws-secret-access-key if specified. [aws-iam only]")

	fs.StringVar(&a.secretAccessKey, "aws-secret-access-key", "",
		"AWS secret access key to use. Requires -aws-access-key-id if specified. [aws-iam only]")

	fs.StringVar(&a.sessionToken, "aws-session-token", "",
		"AWS session token to use. Requires -aws-access-key-id and -aws-secret-access-key if "+
			"specified. [aws-iam only]")
	return fs
}

// checkFlags makes sure that the flags of the aws-iam auth method agree.
func (a *AWSLogin) checkFlags() error {
	if !a.autoBearerToken {
		if a.includeEntity || a.stsEndpoint != "" || a.region != "" || a.serverIDHeaderValue != "" ||
			a.accessKeyID != "" || a.secretAccessKey != "" || a.sessionToken != "" {
			return errors.New("Missing '-aws-auto-bearer-token' flag") //nolint:staticcheck // ST1005: the command writes this text as its error line.
		}
	}
	if a.accessKeyID != "" && a.secretAccessKey == "" {
		return errors.New("Missing '-aws-secret-access-key' flag") //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	if a.secretAccessKey != "" && a.accessKeyID == "" {
		return errors.New("Missing '-aws-access-key-id' flag") //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	if a.sessionToken != "" && (a.accessKeyID == "" || a.secretAccessKey == "") {
		return errors.New("Missing '-aws-access-key-id' and '-aws-secret-access-key' flags") //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	return nil
}

// createAWSBearerToken makes a bearer token for the AWS IAM auth method. It
// finds the AWS credentials in the standard sources, or it uses the
// credentials of the flags. The credentials sign the AWS API requests.
//
// The bearer token contains a signed `sts:GetCallerIdentity` request. If the
// operator sets `-aws-include-entity`, the token also contains a signed
// `iam:GetRole` or `iam:GetUser` request. The AWS credentials give the role
// name or the user name for that request.
func (a *AWSLogin) createAWSBearerToken() (string, error) {
	ctx := context.Background()

	// Use the credentials from the flags if the operator gives them.
	var creds aws.CredentialsProvider
	if a.accessKeyID != "" {
		creds = credentials.NewStaticCredentialsProvider(a.accessKeyID, a.secretAccessKey, a.sessionToken)
	}

	// LoadDefaultConfig gets the region and the credentials from the standard
	// sources: the environment, ~/.aws/config, ~/.aws/credentials and the
	// EC2 or ECS metadata. LoadDefaultConfig ignores an empty region and a nil
	// provider, and gets these values from the standard sources.
	cfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion(a.region),
		awsconfig.WithCredentialsProvider(creds),
	)
	if err != nil {
		return "", err
	}
	if cfg.Region == "" {
		return "", errors.New("AWS region not found")
	}
	if cfg.Credentials == nil {
		return "", errors.New("AWS credentials not found")
	}

	loginData, err := iamauth.GenerateLoginData(&iamauth.LoginInput{
		Creds:                  cfg.Credentials,
		Config:                 &cfg,
		IncludeIAMEntity:       a.includeEntity,
		STSEndpoint:            a.stsEndpoint,
		STSRegion:              cfg.Region,
		Logger:                 logging.NewHclogStderr(),
		ServerIDHeaderValue:    a.serverIDHeaderValue,
		ServerIDHeaderName:     awsauth.IAMServerIDHeaderName,
		GetEntityMethodHeader:  awsauth.GetEntityMethodHeader,
		GetEntityURLHeader:     awsauth.GetEntityURLHeader,
		GetEntityHeadersHeader: awsauth.GetEntityHeadersHeader,
		GetEntityBodyHeader:    awsauth.GetEntityBodyHeader,
	})
	if err != nil {
		return "", err
	}

	loginDataJSON, err := json.Marshal(loginData)
	if err != nil {
		return "", err
	}
	return string(loginDataJSON), nil
}
