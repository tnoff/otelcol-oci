// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ociobjectstorageexporter // import "github.com/tnoff/otelcol-oci/exporter/ociobjectstorageexporter"

import (
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/collector/config/configcompression"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
	"go.uber.org/multierr"
)

// AuthType selects how requests to Object Storage are signed.
type AuthType string

const (
	// AuthConfigFile signs with the user in an OCI config file (~/.oci/config by default).
	AuthConfigFile AuthType = "config_file"
	// AuthResourcePrincipal signs with a resource principal. The OCI SDK reads it from the
	// OCI_RESOURCE_PRINCIPAL_* environment variables (and the files they name), and re-reads those files as the
	// token nears expiry.
	AuthResourcePrincipal AuthType = "resource_principal"
	// AuthInstancePrincipal signs with the instance principal of the compute instance the collector runs on.
	AuthInstancePrincipal AuthType = "instance_principal"
	// AuthOKEWorkloadIdentity signs with the workload identity of the pod, in an enhanced OKE cluster.
	AuthOKEWorkloadIdentity AuthType = "oke_workload_identity"
)

// MarshalerType selects the encoding of the objects.
type MarshalerType string

const (
	// OtlpProtobuf writes OTLP protobuf.
	OtlpProtobuf MarshalerType = "otlp_proto"
	// OtlpJSON writes OTLP JSON, one document on a single line.
	OtlpJSON MarshalerType = "otlp_json"
)

// Storage tiers an object can be written to.
const (
	TierStandard         = "Standard"
	TierInfrequentAccess = "InfrequentAccess"
	TierArchive          = "Archive"
)

// UploaderConfig holds the settings of the Object Storage client and of where objects are written.
type UploaderConfig struct {
	// Region is the OCI region of the bucket, for example us-sanjose-1.
	Region string `mapstructure:"region"`
	// Namespace is the Object Storage namespace of the tenancy. When empty it is looked up with GetNamespace at
	// start, which needs a permission that a policy limited to one bucket does not grant: set it in that case.
	Namespace string `mapstructure:"namespace"`
	// Bucket is the bucket the objects are written to.
	Bucket string `mapstructure:"bucket"`
	// BasePrefix is the root key (directory) prefix of the objects.
	BasePrefix string `mapstructure:"base_prefix"`
	// Prefix is the key (directory) prefix below BasePrefix.
	Prefix string `mapstructure:"prefix"`
	// PartitionFormat is the time partition of the key, in strftime format.
	PartitionFormat string `mapstructure:"partition_format"`
	// PartitionTimezone is the timezone of the partition time. Defaults to the local timezone.
	PartitionTimezone string `mapstructure:"partition_timezone"`
	// FilePrefix is put in front of the file name of every object.
	FilePrefix string `mapstructure:"file_prefix"`
	// Endpoint overrides the Object Storage endpoint, for example a private endpoint or a test server.
	Endpoint string `mapstructure:"endpoint"`

	// Auth selects how requests are signed. Defaults to config_file.
	Auth AuthType `mapstructure:"auth"`
	// ConfigFile is the path of the OCI config file for the config_file auth. Defaults to ~/.oci/config.
	ConfigFile string `mapstructure:"config_file"`
	// Profile is the profile of the OCI config file for the config_file auth. Defaults to DEFAULT.
	Profile string `mapstructure:"profile"`

	// StorageTier is the storage tier of the objects: Standard, InfrequentAccess or Archive. Defaults to the
	// bucket's default tier.
	StorageTier string `mapstructure:"storage_tier"`
	// Compression is applied to the marshaled data before it is uploaded.
	Compression configcompression.Type `mapstructure:"compression"`
	// CompressionSettings configures the compression algorithm.
	CompressionSettings configcompression.CompressionParams `mapstructure:"compression_settings,omitempty"`
	// UniqueKeyFuncName selects how the unique part of the file name is made. Empty is a random number;
	// uuidv7 is a UUID version 7.
	UniqueKeyFuncName string `mapstructure:"unique_key_func_name"`
}

// ResourceAttrsToOCI maps parts of the object key to resource attributes.
type ResourceAttrsToOCI struct {
	// Bucket is the resource attribute whose value replaces the configured bucket.
	Bucket string `mapstructure:"bucket"`
	// Prefix is the resource attribute whose value replaces the configured prefix.
	Prefix string `mapstructure:"prefix"`
	// prevent unkeyed literal initialization
	_ struct{}
}

// Config contains the configuration of the exporter.
type Config struct {
	BackOffConfig configretry.BackOffConfig `mapstructure:"retry_on_failure"`

	QueueSettings   configoptional.Optional[exporterhelper.QueueBatchConfig] `mapstructure:"sending_queue"`
	TimeoutSettings exporterhelper.TimeoutConfig                             `mapstructure:",squash"` // squash ensures fields are correctly decoded in embedded struct.
	Uploader        UploaderConfig                                           `mapstructure:"ociuploader"`
	MarshalerName   MarshalerType                                            `mapstructure:"marshaler"`

	ResourceAttrsToOCI ResourceAttrsToOCI `mapstructure:"resource_attrs_to_ociobjectstorage"`
}

// Validate checks the configuration.
func (c *Config) Validate() error {
	var errs error
	u := c.Uploader

	if u.Region == "" {
		errs = multierr.Append(errs, errors.New("region is required"))
	}
	if u.Bucket == "" && c.ResourceAttrsToOCI.Bucket == "" {
		errs = multierr.Append(errs, errors.New("bucket is required, or resource_attrs_to_ociobjectstorage.bucket"))
	}

	switch u.Auth {
	case AuthConfigFile, AuthResourcePrincipal, AuthInstancePrincipal, AuthOKEWorkloadIdentity:
	default:
		errs = multierr.Append(errs, fmt.Errorf("invalid auth %q, must be config_file, resource_principal, instance_principal or oke_workload_identity", u.Auth))
	}
	if u.Auth != AuthConfigFile && (u.ConfigFile != "" || u.Profile != "") {
		errs = multierr.Append(errs, errors.New("config_file and profile only apply to the config_file auth"))
	}

	switch u.StorageTier {
	case "", TierStandard, TierInfrequentAccess, TierArchive:
	default:
		errs = multierr.Append(errs, fmt.Errorf("invalid storage_tier %q, must be Standard, InfrequentAccess or Archive", u.StorageTier))
	}

	switch c.MarshalerName {
	case OtlpJSON, OtlpProtobuf:
	default:
		errs = multierr.Append(errs, fmt.Errorf("invalid marshaler %q, must be otlp_json or otlp_proto", c.MarshalerName))
	}

	if err := u.Compression.ValidateParams(u.CompressionSettings); err != nil {
		errs = multierr.Append(errs, fmt.Errorf("invalid compression settings: %w", err))
	}

	switch u.UniqueKeyFuncName {
	case "", "uuidv7":
	default:
		errs = multierr.Append(errs, fmt.Errorf("invalid unique_key_func_name %q, must be uuidv7 or empty", u.UniqueKeyFuncName))
	}

	if u.PartitionTimezone != "" {
		if _, err := time.LoadLocation(u.PartitionTimezone); err != nil {
			errs = multierr.Append(errs, fmt.Errorf("invalid partition_timezone: %w", err))
		}
	}
	return errs
}
