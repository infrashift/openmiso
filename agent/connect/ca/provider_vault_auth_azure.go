// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/hashicorp/go-cleanhttp"
	"github.com/infrashift/openmiso/agent/structs"
)

// NewAzureAuthClient makes the client of the Vault Azure auth method. It reads
// the login data from the Azure instance metadata service.
func NewAzureAuthClient(authMethod *structs.VaultAuthMethod) (*VaultAuthClient, error) {
	return newAzureAuthClient(authMethod, defaultAzureMetadata())
}

// newAzureAuthClient makes the client of the Vault Azure auth method with the
// given metadata service. The tests give a test server.
func newAzureAuthClient(authMethod *structs.VaultAuthMethod, md azureMetadata) (*VaultAuthClient, error) {
	params := authMethod.Params
	authClient := NewVaultAPIAuthClient(authMethod, "")
	// check for login data already in params (for backwards compatibility)
	legacyKeys := []string{
		"vm_name", "vmss_name", "resource_group_name", "subscription_id", paramJWT,
	}
	if legacyCheck(params, legacyKeys...) {
		return authClient, nil
	}

	role, ok := params[paramRole].(string)
	if !ok || strings.TrimSpace(role) == "" {
		return nil, fmt.Errorf("missing 'role' value")
	}
	resource, ok := params["resource"].(string)
	if !ok || strings.TrimSpace(resource) == "" {
		return nil, fmt.Errorf("missing 'resource' value")
	}

	authClient.LoginDataGen = md.loginData
	return authClient, nil
}

// azureMetadata is the Azure instance metadata service.
type azureMetadata struct {
	instanceEndpoint string
	identityEndpoint string
	// apiVersion must be 2018-02-01 or later for the identity metadata.
	apiVersion string
}

// defaultAzureMetadata returns the metadata service of an Azure instance.
func defaultAzureMetadata() azureMetadata {
	return azureMetadata{
		instanceEndpoint: "http://169.254.169.254/metadata/instance",
		identityEndpoint: "http://169.254.169.254/metadata/identity/oauth2/token",
		apiVersion:       "2018-02-01",
	}
}

type instanceData struct {
	Compute Compute
}

// Compute is the compute part of the Azure instance metadata.
type Compute struct {
	Name              string
	ResourceGroupName string
	SubscriptionID    string
	VMScaleSetName    string
}
type identityData struct {
	AccessToken string `json:"access_token"`
}

// AzureLoginDataGen reads the login data from the Azure instance metadata
// service.
func AzureLoginDataGen(authMethod *structs.VaultAuthMethod) (map[string]any, error) {
	return defaultAzureMetadata().loginData(authMethod)
}

// loginData reads the login data from the metadata service.
func (md azureMetadata) loginData(authMethod *structs.VaultAuthMethod) (map[string]any, error) {
	params := authMethod.Params
	role, err := stringParam(params, paramRole)
	if err != nil {
		return nil, err
	}
	resource, err := stringParam(params, "resource")
	if err != nil {
		return nil, err
	}
	metaConf := map[string]string{
		paramRole:  role,
		"resource": resource,
	}
	if objectID, ok := params["object_id"].(string); ok {
		metaConf["object_id"] = objectID
	}
	if clientID, ok := params["client_id"].(string); ok {
		metaConf["client_id"] = clientID
	}

	// Fetch instance data
	var instance instanceData
	body, err := md.get(md.instanceEndpoint, nil)
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal(body, &instance)
	if err != nil {
		return nil, fmt.Errorf("error parsing instance metadata response: %w", err)
	}

	// Fetch JWT
	var identity identityData
	body, err = md.get(md.identityEndpoint, metaConf)
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal(body, &identity)
	if err != nil {
		return nil, fmt.Errorf("error parsing instance metadata response: %w", err)
	}

	data := map[string]interface{}{
		paramRole:             role,
		"vm_name":             instance.Compute.Name,
		"vmss_name":           instance.Compute.VMScaleSetName,
		"resource_group_name": instance.Compute.ResourceGroupName,
		"subscription_id":     instance.Compute.SubscriptionID,
		paramJWT:              identity.AccessToken,
	}

	return data, nil
}

// get reads one endpoint of the metadata service.
func (md azureMetadata) get(endpoint string, query map[string]string) (body []byte, err error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return nil, err
	}

	q := req.URL.Query()
	q.Add("api-version", md.apiVersion)
	for k, v := range query {
		q.Add(k, v)
	}
	req.URL.RawQuery = q.Encode()
	req.Header.Set("Metadata", "true")
	req.Header.Set("User-Agent", "OpenMiso")

	client := cleanhttp.DefaultClient()
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("error fetching metadata from %s: %w", endpoint, err)
	}

	if resp == nil {
		return nil, fmt.Errorf("empty response fetching metadata from %s", endpoint)
	}

	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("error closing metadata response from %s: %w", endpoint, closeErr)
		}
	}()
	body, err = io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("error reading metadata from %s: %w", endpoint, err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("error response in metadata from %s: %s", endpoint, body)
	}

	return body, nil
}
