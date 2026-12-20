// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ociobjectstorageexporter // import "github.com/tnoff/otelcol-oci/exporter/ociobjectstorageexporter"

import (
	"context"
	"fmt"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/common/auth"
	"github.com/oracle/oci-go-sdk/v65/objectstorage"
)

var noRetry = common.NoRetryPolicy()

// configurationProvider returns the signer of the configured auth.
func configurationProvider(u UploaderConfig) (common.ConfigurationProvider, error) {
	switch u.Auth {
	case AuthResourcePrincipal:
		var (
			p   auth.ConfigurationProviderWithClaimAccess
			err error
		)
		if u.Region != "" {
			p, err = auth.ResourcePrincipalConfigurationProviderForRegion(common.StringToRegion(u.Region))
		} else {
			p, err = auth.ResourcePrincipalConfigurationProvider()
		}
		if err != nil {
			return nil, fmt.Errorf("resource principal: %w", err)
		}
		return p, nil
	case AuthInstancePrincipal:
		p, err := auth.InstancePrincipalConfigurationProvider()
		if err != nil {
			return nil, fmt.Errorf("instance principal: %w", err)
		}
		return p, nil
	case AuthOKEWorkloadIdentity:
		p, err := auth.OkeWorkloadIdentityConfigurationProvider()
		if err != nil {
			return nil, fmt.Errorf("OKE workload identity: %w", err)
		}
		return p, nil
	case AuthConfigFile:
		if u.ConfigFile == "" && u.Profile == "" {
			return common.DefaultConfigProvider(), nil
		}
		profile := u.Profile
		if profile == "" {
			profile = "DEFAULT"
		}
		if u.ConfigFile == "" {
			return common.CustomProfileConfigProvider("", profile), nil
		}
		p, err := common.ConfigurationProviderFromFileWithProfile(u.ConfigFile, profile, "")
		if err != nil {
			return nil, fmt.Errorf("config file %q: %w", u.ConfigFile, err)
		}
		return p, nil
	default:
		return nil, fmt.Errorf("unknown auth %q", u.Auth)
	}
}

// newClient builds the Object Storage client of the configuration, and returns it with the namespace to use:
// the configured one, or the tenancy's own, looked up with GetNamespace.
func newClient(ctx context.Context, u UploaderConfig) (objectstorage.ObjectStorageClient, string, error) {
	provider, err := configurationProvider(u)
	if err != nil {
		return objectstorage.ObjectStorageClient{}, "", err
	}
	return newClientWithProvider(ctx, u, provider)
}

func newClientWithProvider(ctx context.Context, u UploaderConfig, provider common.ConfigurationProvider) (objectstorage.ObjectStorageClient, string, error) {
	client, err := objectstorage.NewObjectStorageClientWithConfigurationProvider(provider)
	if err != nil {
		return objectstorage.ObjectStorageClient{}, "", fmt.Errorf("create the Object Storage client: %w", err)
	}
	if u.Region != "" {
		client.SetRegion(u.Region)
	}
	if u.Endpoint != "" {
		client.Host = u.Endpoint
	}

	namespace := u.Namespace
	if namespace == "" {
		resp, err := client.GetNamespace(ctx, objectstorage.GetNamespaceRequest{
			RequestMetadata: common.RequestMetadata{RetryPolicy: &noRetry},
		})
		if err != nil {
			return objectstorage.ObjectStorageClient{}, "", fmt.Errorf("look up the Object Storage namespace (set namespace if the policy does not allow it): %w", err)
		}
		if resp.Value == nil {
			return objectstorage.ObjectStorageClient{}, "", fmt.Errorf("look up the Object Storage namespace: empty answer")
		}
		namespace = *resp.Value
	}
	return client, namespace, nil
}
