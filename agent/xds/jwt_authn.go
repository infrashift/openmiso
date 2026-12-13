// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"encoding/base64"
	"fmt"

	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_route_v3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	envoy_http_jwt_authn_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/jwt_authn/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"github.com/infrashift/openmiso/agent/structs"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/emptypb"
)

const (
	jwtEnvoyFilter       = "envoy.filters.http.jwt_authn"
	jwtMetadataKeyPrefix = "jwt_payload"
	jwksClusterPrefix    = "jwks_cluster"
)

// makeJWTAuthFilter makes the JWT filter for Envoy. The filter has only the providers
// that the intentions refer to.
//
// For example, the providers are okta, auth0 and fusionAuth, and the intentions refer
// only to okta. Then the filter has only okta in its list of providers.
func makeJWTAuthFilter(providerMap map[string]*structs.JWTProviderConfigEntry, intentions structs.SimplifiedIntentions) (*envoy_http_v3.HttpFilter, error) {
	providers := map[string]*envoy_http_jwt_authn_v3.JwtProvider{}
	var jwtRequirements []*envoy_http_jwt_authn_v3.JwtRequirement

	for _, intention := range intentions {
		if intention.JWT == nil && !hasJWTconfig(intention.Permissions) {
			continue
		}
		reqs, err := addJWTProviders(providers, providerMap, intention)
		if err != nil {
			return nil, err
		}
		jwtRequirements = append(jwtRequirements, reqs...)
	}

	if len(jwtRequirements) == 0 {
		// do not add jwt_authn filter when intentions don't have JWTs
		return nil, nil //nolint:nilnil // No filter is not an error.
	}

	cfg := &envoy_http_jwt_authn_v3.JwtAuthentication{
		Providers: providers,
		Rules: []*envoy_http_jwt_authn_v3.RequirementRule{
			{
				Match: &envoy_route_v3.RouteMatch{
					PathSpecifier: &envoy_route_v3.RouteMatch_Prefix{Prefix: "/"},
				},
				RequirementType: makeJWTRequirementRule(andJWTRequirements(jwtRequirements)),
			},
		},
	}
	return makeEnvoyHTTPFilter(jwtEnvoyFilter, cfg)
}

// addJWTProviders adds the Envoy config of each provider of the intention
// that is not in providers yet. It returns the requirements of the new
// providers.
func addJWTProviders(
	providers map[string]*envoy_http_jwt_authn_v3.JwtProvider,
	providerMap map[string]*structs.JWTProviderConfigEntry,
	intention *structs.Intention,
) ([]*envoy_http_jwt_authn_v3.JwtRequirement, error) {
	var reqs []*envoy_http_jwt_authn_v3.JwtRequirement
	for _, p := range collectJWTProviders(intention) {
		providerName := p.Name
		if _, ok := providers[providerName]; ok {
			continue
		}

		providerCE, ok := providerMap[providerName]
		if !ok {
			return nil, fmt.Errorf("provider specified in intention does not exist. Provider name: %s", providerName)
		}

		envoyCfg, err := buildJWTProviderConfig(providerCE)
		if err != nil {
			return nil, err
		}
		providers[providerName] = envoyCfg
		reqs = append(reqs, providerToJWTRequirement(providerCE))
	}
	return reqs, nil
}

func makeJWTRequirementRule(r *envoy_http_jwt_authn_v3.JwtRequirement) *envoy_http_jwt_authn_v3.RequirementRule_Requires {
	return &envoy_http_jwt_authn_v3.RequirementRule_Requires{
		Requires: r,
	}
}

// andJWTRequirements combines a list of `JwtRequirement` values into one `JwtRequirement`.
func andJWTRequirements(reqs []*envoy_http_jwt_authn_v3.JwtRequirement) *envoy_http_jwt_authn_v3.JwtRequirement {
	switch len(reqs) {
	case 0:
		return nil
	case 1:
		return reqs[0]
	default:
		return &envoy_http_jwt_authn_v3.JwtRequirement{
			RequiresType: &envoy_http_jwt_authn_v3.JwtRequirement_RequiresAll{
				RequiresAll: &envoy_http_jwt_authn_v3.JwtRequirementAndList{
					Requirements: reqs,
				},
			},
		}
	}
}

// providerToJWTRequirement makes the Envoy `JwtRequirement` of the provider.
//
// Note: the RBAC filter makes the allow or deny decision. So the result uses
// `allow_missing_or_failed`, and Envoy always accepts the request.
func providerToJWTRequirement(provider *structs.JWTProviderConfigEntry) *envoy_http_jwt_authn_v3.JwtRequirement {
	return &envoy_http_jwt_authn_v3.JwtRequirement{
		RequiresType: &envoy_http_jwt_authn_v3.JwtRequirement_RequiresAny{
			RequiresAny: &envoy_http_jwt_authn_v3.JwtRequirementOrList{
				Requirements: []*envoy_http_jwt_authn_v3.JwtRequirement{
					{
						RequiresType: &envoy_http_jwt_authn_v3.JwtRequirement_ProviderName{
							ProviderName: provider.Name,
						},
					},
					// We use allowMissingOrFailed to allow rbac filter to do the validation
					{
						RequiresType: &envoy_http_jwt_authn_v3.JwtRequirement_AllowMissingOrFailed{
							AllowMissingOrFailed: &emptypb.Empty{},
						},
					},
				},
			},
		},
	}
}

// collectJWTProviders returns a list of all top level and permission level referenced providers.
func collectJWTProviders(i *structs.Intention) []*structs.IntentionJWTProvider {
	// get permission level providers
	reqs := getPermissionsProviders(i.Permissions)

	if i.JWT != nil {
		// get top level providers
		reqs = append(reqs, i.JWT.Providers...)
	}

	return reqs
}

func getPermissionsProviders(perms []*structs.IntentionPermission) []*structs.IntentionJWTProvider {
	var reqs []*structs.IntentionJWTProvider
	for _, p := range perms {
		if p.JWT == nil {
			continue
		}

		reqs = append(reqs, p.JWT.Providers...)
	}

	return reqs
}

// buildPayloadInMetadataKey makes a unique payload key for each provider. So the
// filter validates and forwards the claims under the correct provider. The RBAC
// filter uses the forwarded payload and other data (for example, the service
// identity) to verify access to a resource.
//
// For example, the payload key of a provider with the name okta is jwt_payload_okta.
func buildPayloadInMetadataKey(providerName string) string {
	return jwtMetadataKeyPrefix + "_" + providerName
}

func buildJWTProviderConfig(p *structs.JWTProviderConfigEntry) (*envoy_http_jwt_authn_v3.JwtProvider, error) {
	envoyCfg := envoy_http_jwt_authn_v3.JwtProvider{
		Issuer:            p.Issuer,
		Audiences:         p.Audiences,
		PayloadInMetadata: buildPayloadInMetadataKey(p.Name),
	}

	if p.Forwarding != nil {
		envoyCfg.ForwardPayloadHeader = p.Forwarding.HeaderName
		envoyCfg.PadForwardPayloadHeader = p.Forwarding.PadForwardPayloadHeader
	}

	local := p.JSONWebKeySet.Local
	remote := p.JSONWebKeySet.Remote
	switch {
	case local != nil:
		specifier, err := makeLocalJWKS(local, p.Name)
		if err != nil {
			return nil, err
		}
		envoyCfg.JwksSourceSpecifier = specifier
	case remote != nil && remote.URI != "":
		envoyCfg.JwksSourceSpecifier = makeRemoteJWKS(remote, p.Name)
	default:
		return nil, fmt.Errorf("invalid jwt provider config; missing JSONWebKeySet for provider: %s", p.Name)
	}

	for _, location := range p.Locations {
		switch {
		case location.Header != nil:
			// only setting forward here because it is only useful for headers not the other options
			envoyCfg.Forward = location.Header.Forward
			envoyCfg.FromHeaders = append(envoyCfg.FromHeaders, &envoy_http_jwt_authn_v3.JwtHeader{
				Name:        location.Header.Name,
				ValuePrefix: location.Header.ValuePrefix,
			})
		case location.QueryParam != nil:
			envoyCfg.FromParams = append(envoyCfg.FromParams, location.QueryParam.Name)
		case location.Cookie != nil:
			envoyCfg.FromCookies = append(envoyCfg.FromCookies, location.Cookie.Name)
		}
	}

	return &envoyCfg, nil
}

func makeLocalJWKS(l *structs.LocalJWKS, pName string) (*envoy_http_jwt_authn_v3.JwtProvider_LocalJwks, error) {
	switch {
	case l.JWKS != "":
		decodedJWKS, err := base64.StdEncoding.DecodeString(l.JWKS)
		if err != nil {
			return nil, err
		}
		return &envoy_http_jwt_authn_v3.JwtProvider_LocalJwks{
			LocalJwks: &envoy_core_v3.DataSource{
				Specifier: &envoy_core_v3.DataSource_InlineString{
					InlineString: string(decodedJWKS),
				},
			},
		}, nil
	case l.Filename != "":
		return &envoy_http_jwt_authn_v3.JwtProvider_LocalJwks{
			LocalJwks: &envoy_core_v3.DataSource{
				Specifier: &envoy_core_v3.DataSource_Filename{
					Filename: l.Filename,
				},
			},
		}, nil
	default:
		return nil, fmt.Errorf("invalid jwt provider config; missing JWKS/Filename for local provider: %s", pName)
	}
}

func makeRemoteJWKS(r *structs.RemoteJWKS, providerName string) *envoy_http_jwt_authn_v3.JwtProvider_RemoteJwks {
	remoteSpecifier := envoy_http_jwt_authn_v3.JwtProvider_RemoteJwks{
		RemoteJwks: &envoy_http_jwt_authn_v3.RemoteJwks{
			HttpUri: &envoy_core_v3.HttpUri{
				Uri:              r.URI,
				HttpUpstreamType: &envoy_core_v3.HttpUri_Cluster{Cluster: makeJWKSClusterName(providerName)},
			},
			AsyncFetch: &envoy_http_jwt_authn_v3.JwksAsyncFetch{
				FastListener: r.FetchAsynchronously,
			},
		},
	}
	timeOutSecond := int64(r.RequestTimeoutMs) / 1000
	remoteSpecifier.RemoteJwks.HttpUri.Timeout = &durationpb.Duration{Seconds: timeOutSecond}
	// CacheDuration is a time.Duration. Before this change, the code sent its
	// nanoseconds to Envoy as seconds. So Envoy kept the keys for too long.
	if r.CacheDuration > 0 {
		remoteSpecifier.RemoteJwks.CacheDuration = durationpb.New(r.CacheDuration)
	}

	p := buildJWTRetryPolicy(r.RetryPolicy)
	if p != nil {
		remoteSpecifier.RemoteJwks.RetryPolicy = p
	}

	return &remoteSpecifier
}

func makeJWKSClusterName(providerName string) string {
	return fmt.Sprintf("%s_%s", jwksClusterPrefix, providerName)
}

func buildJWTRetryPolicy(r *structs.JWKSRetryPolicy) *envoy_core_v3.RetryPolicy {
	var pol envoy_core_v3.RetryPolicy
	if r == nil {
		return nil
	}

	if r.RetryPolicyBackOff != nil {
		pol.RetryBackOff = &envoy_core_v3.BackoffStrategy{
			BaseInterval: structs.DurationToProto(r.RetryPolicyBackOff.BaseInterval),
			MaxInterval:  structs.DurationToProto(r.RetryPolicyBackOff.MaxInterval),
		}
	}

	pol.NumRetries = makeUint32Value(r.NumRetries)

	return &pol
}

func hasJWTconfig(p []*structs.IntentionPermission) bool {
	for _, perm := range p {
		if perm.JWT != nil {
			return true
		}
	}
	return false
}
