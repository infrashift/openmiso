// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"errors"
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
)

// uuidLength is the length of a UUID in its text form.
const uuidLength = 36

// idFromPrefix returns the one ID in ids that starts with prefix. kind names
// the type of the ID in the errors, for example "token". If no ID matches and
// notFound is not nil, the error wraps notFound.
func idFromPrefix(ids []string, prefix, kind string, notFound error) (string, error) {
	match := ""
	for _, id := range ids {
		if !strings.HasPrefix(id, prefix) {
			continue
		}
		if match != "" {
			return "", fmt.Errorf("partial %s ID is not unique", kind)
		}
		match = id
	}
	if match == "" && notFound != nil {
		return "", fmt.Errorf("no such %s ID with prefix: %s: %w", kind, prefix, notFound)
	}
	if match == "" {
		return "", fmt.Errorf("no such %s ID with prefix: %s", kind, prefix)
	}
	return match, nil
}

// GetTokenAccessorIDFromPartial returns the accessor ID of the token whose
// accessor ID starts with partialAccessorID. A full UUID and "anonymous"
// need no lookup.
func GetTokenAccessorIDFromPartial(client *api.Client, partialAccessorID string) (string, error) {
	if partialAccessorID == "anonymous" {
		return acl.AnonymousTokenID, nil
	}
	if len(partialAccessorID) == uuidLength {
		return partialAccessorID, nil
	}

	tokens, _, err := client.ACL().TokenList(nil)
	if err != nil {
		return "", err
	}
	ids := make([]string, 0, len(tokens))
	for _, token := range tokens {
		ids = append(ids, token.AccessorID)
	}
	return idFromPrefix(ids, partialAccessorID, "token", nil)
}

// builtinPolicyID returns the ID of the built-in policy with the name or the
// ID nameOrID.
func builtinPolicyID(nameOrID string) (string, bool) {
	for id := range structs.ACLBuiltinPolicies {
		if structs.ACLBuiltinPolicies[id].Name == nameOrID {
			return id, true
		}
	}
	if policy, ok := structs.ACLBuiltinPolicies[nameOrID]; ok {
		return policy.ID, true
	}
	return "", false
}

// GetPolicyIDFromPartial returns the ID of the policy whose ID starts with
// partialID. It first examines the names and the IDs of the built-in
// policies. A full UUID needs no lookup.
func GetPolicyIDFromPartial(client *api.Client, partialID string) (string, error) {
	if id, ok := builtinPolicyID(partialID); ok {
		return id, nil
	}
	if len(partialID) == uuidLength {
		return partialID, nil
	}

	policies, _, err := client.ACL().PolicyList(nil)
	if err != nil {
		return "", err
	}
	ids := make([]string, 0, len(policies))
	for _, policy := range policies {
		ids = append(ids, policy.ID)
	}
	return idFromPrefix(ids, partialID, "policy", nil)
}

// GetPolicyIDFromFlags returns the ID of the policy that the -id flag or the
// -name flag of a command gives. partialID can be an ID prefix. partialID has
// priority over name.
func GetPolicyIDFromFlags(client *api.Client, partialID, name string) (string, error) {
	if partialID != "" {
		return GetPolicyIDFromPartial(client, partialID)
	}
	return GetPolicyIDByName(client, name)
}

// GetPolicyByName returns the policy with the name name. It returns nil and
// no error if the policy does not exist.
func GetPolicyByName(client *api.Client, name string) (*api.ACLPolicy, error) {
	if name == "" {
		return nil, errors.New("no name specified")
	}

	policy, _, err := client.ACL().PolicyReadByName(name, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to find policy with name %s: %w", name, err)
	}

	return policy, nil
}

// GetPolicyIDByName returns the ID of the policy with the name name.
func GetPolicyIDByName(client *api.Client, name string) (string, error) {
	policy, err := GetPolicyByName(client, name)
	if err != nil {
		return "", err
	}
	// The API returns no policy and no error for a name that does not exist.
	if policy == nil {
		return "", fmt.Errorf("no policy with the name %q", name)
	}

	return policy.ID, nil
}

// GetRoleIDFromPartial returns the ID of the role whose ID starts with
// partialID. A full UUID needs no lookup.
func GetRoleIDFromPartial(client *api.Client, partialID string) (string, error) {
	if len(partialID) == uuidLength {
		return partialID, nil
	}

	roles, _, err := client.ACL().RoleList(nil)
	if err != nil {
		return "", err
	}
	ids := make([]string, 0, len(roles))
	for _, role := range roles {
		ids = append(ids, role.ID)
	}
	return idFromPrefix(ids, partialID, "role", nil)
}

// GetRoleIDByName returns the ID of the role with the name name.
func GetRoleIDByName(client *api.Client, name string) (string, error) {
	if name == "" {
		return "", errors.New("no name specified")
	}

	roles, _, err := client.ACL().RoleList(nil)
	if err != nil {
		return "", err
	}

	for _, role := range roles {
		if role.Name == name {
			return role.ID, nil
		}
	}

	return "", fmt.Errorf("no such role with name %s", name)
}

// GetBindingRuleIDFromPartial returns the ID of the binding rule whose ID
// starts with partialID. A full UUID needs no lookup. If no rule matches,
// the error wraps acl.ErrNotFound.
func GetBindingRuleIDFromPartial(client *api.Client, partialID string) (string, error) {
	if len(partialID) == uuidLength {
		return partialID, nil
	}

	rules, _, err := client.ACL().BindingRuleList("", nil)
	if err != nil {
		return "", err
	}
	ids := make([]string, 0, len(rules))
	for _, rule := range rules {
		ids = append(ids, rule.ID)
	}
	return idFromPrefix(ids, partialID, "rule", acl.ErrNotFound)
}

// ExtractServiceIdentities parses the values of the -service-identity flag.
// Each value is "<service>" or "<service>:<dc1>,<dc2>".
func ExtractServiceIdentities(serviceIdents []string) ([]*api.ACLServiceIdentity, error) {
	if len(serviceIdents) == 0 {
		return nil, nil
	}
	out := make([]*api.ACLServiceIdentity, 0, len(serviceIdents))
	for _, svcidRaw := range serviceIdents {
		parts := strings.Split(svcidRaw, ":")
		switch len(parts) {
		case 2:
			out = append(out, &api.ACLServiceIdentity{
				ServiceName: parts[0],
				Datacenters: strings.Split(parts[1], ","),
			})
		case 1:
			out = append(out, &api.ACLServiceIdentity{
				ServiceName: parts[0],
			})
		default:
			return nil, fmt.Errorf("malformed -service-identity argument: %q", svcidRaw)
		}
	}
	return out, nil
}

// ExtractNodeIdentities parses the values of the -node-identity flag. Each
// value is "<node>:<datacenter>".
func ExtractNodeIdentities(nodeIdents []string) ([]*api.ACLNodeIdentity, error) {
	if len(nodeIdents) == 0 {
		return nil, nil
	}
	out := make([]*api.ACLNodeIdentity, 0, len(nodeIdents))
	for _, nodeidRaw := range nodeIdents {
		parts := strings.Split(nodeidRaw, ":")
		if len(parts) != 2 {
			return nil, fmt.Errorf("malformed -node-identity argument: %q", nodeidRaw)
		}
		out = append(out, &api.ACLNodeIdentity{
			NodeName:   parts[0],
			Datacenter: parts[1],
		})
	}
	return out, nil
}

// TestKubernetesJWT_A is a valid service account JWT from a minikube setup.
// The tests of the Kubernetes auth method use it.
//
//	{
//	  "iss": "kubernetes/serviceaccount",
//	  "kubernetes.io/serviceaccount/namespace": "default",
//	  "kubernetes.io/serviceaccount/secret.name": "admin-token-qlz42",
//	  "kubernetes.io/serviceaccount/service-account.name": "admin",
//	  "kubernetes.io/serviceaccount/service-account.uid": "738bc251-6532-11e9-b67f-48e6c8b8ecb5",
//	  "sub": "system:serviceaccount:default:admin"
//	}
const TestKubernetesJWT_A = "eyJhbGciOiJSUzI1NiIsImtpZCI6IiJ9.eyJpc3MiOiJrdWJlcm5ldGVzL3NlcnZpY2VhY2NvdW50Iiwia3ViZXJuZXRlcy5pby9zZXJ2aWNlYWNjb3VudC9uYW1lc3BhY2UiOiJkZWZhdWx0Iiwia3ViZXJuZXRlcy5pby9zZXJ2aWNlYWNjb3VudC9zZWNyZXQubmFtZSI6ImFkbWluLXRva2VuLXFsejQyIiwia3ViZXJuZXRlcy5pby9zZXJ2aWNlYWNjb3VudC9zZXJ2aWNlLWFjY291bnQubmFtZSI6ImFkbWluIiwia3ViZXJuZXRlcy5pby9zZXJ2aWNlYWNjb3VudC9zZXJ2aWNlLWFjY291bnQudWlkIjoiNzM4YmMyNTEtNjUzMi0xMWU5LWI2N2YtNDhlNmM4YjhlY2I1Iiwic3ViIjoic3lzdGVtOnNlcnZpY2VhY2NvdW50OmRlZmF1bHQ6YWRtaW4ifQ.ixMlnWrAG7NVuTTKu8cdcYfM7gweS3jlKaEsIBNGOVEjPE7rtXtgMkAwjQTdYR08_0QBjkgzy5fQC5ZNyglSwONJ-bPaXGvhoH1cTnRi1dz9H_63CfqOCvQP1sbdkMeRxNTGVAyWZT76rXoCUIfHP4LY2I8aab0KN9FTIcgZRF0XPTtT70UwGIrSmRpxW38zjiy2ymWL01cc5VWGhJqVysmWmYk3wNp0h5N57H_MOrz4apQR4pKaamzskzjLxO55gpbmZFC76qWuUdexAR7DT2fpbHLOw90atN_NlLMY-VrXyW3-Ei5EhYaVreMB9PSpKwkrA4jULITohV-sxpa1LA" //nolint:revive // var-naming: the tests of other packages use this name.

// TestKubernetesJWT_B is a second valid service account JWT from a minikube
// setup. The tests of the Kubernetes auth method use it.
//
// {
// "iss": "kubernetes/serviceaccount",
// "kubernetes.io/serviceaccount/namespace": "default",
// "kubernetes.io/serviceaccount/secret.name": "demo-token-kmb9n",
// "kubernetes.io/serviceaccount/service-account.name": "demo",
// "kubernetes.io/serviceaccount/service-account.uid": "76091af4-4b56-11e9-ac4b-708b11801cbe",
// "sub": "system:serviceaccount:default:demo"
// }
const TestKubernetesJWT_B = "eyJhbGciOiJSUzI1NiIsImtpZCI6IiJ9.eyJpc3MiOiJrdWJlcm5ldGVzL3NlcnZpY2VhY2NvdW50Iiwia3ViZXJuZXRlcy5pby9zZXJ2aWNlYWNjb3VudC9uYW1lc3BhY2UiOiJkZWZhdWx0Iiwia3ViZXJuZXRlcy5pby9zZXJ2aWNlYWNjb3VudC9zZWNyZXQubmFtZSI6ImRlbW8tdG9rZW4ta21iOW4iLCJrdWJlcm5ldGVzLmlvL3NlcnZpY2VhY2NvdW50L3NlcnZpY2UtYWNjb3VudC5uYW1lIjoiZGVtbyIsImt1YmVybmV0ZXMuaW8vc2VydmljZWFjY291bnQvc2VydmljZS1hY2NvdW50LnVpZCI6Ijc2MDkxYWY0LTRiNTYtMTFlOS1hYzRiLTcwOGIxMTgwMWNiZSIsInN1YiI6InN5c3RlbTpzZXJ2aWNlYWNjb3VudDpkZWZhdWx0OmRlbW8ifQ.ZiAHjijBAOsKdum0Aix6lgtkLkGo9_Tu87dWQ5Zfwnn3r2FejEWDAnftTft1MqqnMzivZ9Wyyki5ZjQRmTAtnMPJuHC-iivqY4Wh4S6QWCJ1SivBv5tMZR79t5t8mE7R1-OHwst46spru1pps9wt9jsA04d3LpV0eeKYgdPTVaQKklxTm397kIMUugA6yINIBQ3Rh8eQqBgNwEmL4iqyYubzHLVkGkoP9MJikFI05vfRiHtYr-piXz6JFDzXMQj9rW6xtMmrBSn79ChbyvC5nz-Nj2rJPnHsb_0rDUbmXY5PpnMhBpdSH-CbZ4j8jsiib6DtaGJhVZeEQ1GjsFAZwQ" //nolint:revive // var-naming: the tests of other packages use this name.
