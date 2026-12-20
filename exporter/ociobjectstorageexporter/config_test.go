// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ociobjectstorageexporter

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configcompression"
	"go.opentelemetry.io/collector/confmap/confmaptest"

	"github.com/tnoff/otelcol-oci/exporter/ociobjectstorageexporter/internal/metadata"
)

func loadConfig(t *testing.T, name string) *Config {
	t.Helper()
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)

	factory := NewFactory()
	cfg := factory.CreateDefaultConfig()
	sub, err := cm.Sub(component.NewIDWithName(metadata.Type, name).String())
	require.NoError(t, err)
	require.NoError(t, sub.Unmarshal(cfg))
	return cfg.(*Config)
}

func TestDefaultConfigNeedsRegionAndBucket(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "region is required")
	assert.Contains(t, err.Error(), "bucket is required")
}

func TestLoadConfig(t *testing.T) {
	minimal := loadConfig(t, "")
	require.NoError(t, minimal.Validate())
	assert.Equal(t, AuthResourcePrincipal, minimal.Uploader.Auth)
	assert.Equal(t, "telemetry_archive", minimal.Uploader.Bucket)
	assert.Equal(t, "tnoff", minimal.Uploader.Namespace)
	assert.Equal(t, OtlpJSON, minimal.MarshalerName)
	assert.Equal(t, "year=%Y/month=%m/day=%d/hour=%H/minute=%M", minimal.Uploader.PartitionFormat)

	archive := loadConfig(t, "archive")
	require.NoError(t, archive.Validate())
	assert.Equal(t, "logs", archive.Uploader.BasePrefix)
	assert.Equal(t, "unknown", archive.Uploader.Prefix)
	assert.Equal(t, "year=%Y/month=%m/day=%d/hour=%H", archive.Uploader.PartitionFormat)
	assert.Equal(t, "UTC", archive.Uploader.PartitionTimezone)
	assert.Equal(t, configcompression.TypeGzip, archive.Uploader.Compression)
	assert.Equal(t, "Standard", archive.Uploader.StorageTier)
	assert.Equal(t, "service.name", archive.ResourceAttrsToOCI.Prefix)
	assert.False(t, archive.BackOffConfig.Enabled)

	file := loadConfig(t, "config_file")
	require.NoError(t, file.Validate())
	assert.Equal(t, AuthConfigFile, file.Uploader.Auth)
	assert.Equal(t, "/etc/oci/config", file.Uploader.ConfigFile)
	assert.Equal(t, "ARCHIVE", file.Uploader.Profile)
}

func TestValidate(t *testing.T) {
	valid := func() *Config {
		cfg := createDefaultConfig().(*Config)
		cfg.Uploader.Region = "us-sanjose-1"
		cfg.Uploader.Bucket = "b"
		return cfg
	}
	require.NoError(t, valid().Validate())

	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"no region", func(c *Config) { c.Uploader.Region = "" }, "region is required"},
		{"no bucket", func(c *Config) { c.Uploader.Bucket = "" }, "bucket is required"},
		{"bucket from attribute", func(c *Config) { c.Uploader.Bucket = ""; c.ResourceAttrsToOCI.Bucket = "bucket" }, ""},
		{"bad auth", func(c *Config) { c.Uploader.Auth = "password" }, "invalid auth"},
		{"empty auth", func(c *Config) { c.Uploader.Auth = "" }, "invalid auth"},
		{"profile without config_file auth", func(c *Config) { c.Uploader.Auth = AuthResourcePrincipal; c.Uploader.Profile = "X" }, "only apply to the config_file auth"},
		{"bad tier", func(c *Config) { c.Uploader.StorageTier = "Cold" }, "invalid storage_tier"},
		{"bad marshaler", func(c *Config) { c.MarshalerName = "sumo_ic" }, "invalid marshaler"},
		{"bad unique key", func(c *Config) { c.Uploader.UniqueKeyFuncName = "ulid" }, "invalid unique_key_func_name"},
		{"bad timezone", func(c *Config) { c.Uploader.PartitionTimezone = "Mars/Base" }, "invalid partition_timezone"},
		{"bad compression level", func(c *Config) {
			c.Uploader.Compression = configcompression.TypeGzip
			c.Uploader.CompressionSettings.Level = 99
		}, "invalid compression settings"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := valid()
			tt.mutate(cfg)
			err := cfg.Validate()
			if tt.want == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}
