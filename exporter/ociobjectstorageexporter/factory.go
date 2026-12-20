// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ociobjectstorageexporter // import "github.com/tnoff/otelcol-oci/exporter/ociobjectstorageexporter"

import (
	"context"
	"errors"
	"strings"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exporterhelper"

	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/batchperresourceattr"
	"github.com/tnoff/otelcol-oci/exporter/ociobjectstorageexporter/internal/metadata"
)

type baseMetricsExporter struct {
	component.Component
	consumer.Metrics
}

type baseLogsExporter struct {
	component.Component
	consumer.Logs
}

type baseTracesExporter struct {
	component.Component
	consumer.Traces
}

// NewFactory creates a factory for the OCI Object Storage exporter.
func NewFactory() exporter.Factory {
	return exporter.NewFactory(
		metadata.Type,
		createDefaultConfig,
		exporter.WithTraces(createTracesExporter, metadata.TracesStability),
		exporter.WithLogs(createLogsExporter, metadata.LogsStability),
		exporter.WithMetrics(createMetricsExporter, metadata.MetricsStability),
	)
}

func createDefaultConfig() component.Config {
	return &Config{
		QueueSettings:   configoptional.Some(exporterhelper.NewDefaultQueueConfig()),
		TimeoutSettings: exporterhelper.NewDefaultTimeoutConfig(),
		BackOffConfig:   configretry.NewDefaultBackOffConfig(),
		Uploader: UploaderConfig{
			Auth:            AuthConfigFile,
			PartitionFormat: "year=%Y/month=%m/day=%d/hour=%H/minute=%M",
		},
		MarshalerName: OtlpJSON,
	}
}

func createLogsExporter(ctx context.Context, params exporter.Settings, config component.Config) (exporter.Logs, error) {
	cfg, err := checkAndCastConfig(config)
	if err != nil {
		return nil, err
	}
	e := newOCIExporter(cfg, "logs", params)
	logsExporter, err := exporterhelper.NewLogs(ctx, params, config, e.ConsumeLogs,
		exporterhelper.WithStart(e.start),
		exporterhelper.WithCapabilities(e.Capabilities()),
		exporterhelper.WithQueue(queueSettings(cfg)),
		exporterhelper.WithRetry(cfg.BackOffConfig),
		exporterhelper.WithTimeout(cfg.TimeoutSettings),
	)
	if err != nil {
		return nil, err
	}
	routingKeys := cfg.ResourceAttrsToOCI.routingKeys()
	if len(routingKeys) == 0 {
		return logsExporter, nil
	}
	return &baseLogsExporter{
		Component: logsExporter,
		Logs: batchperresourceattr.NewMultiBatchPerResourceLogs(
			routingKeys,
			logsExporter,
			batchperresourceattr.WithMetadataInjection(),
		),
	}, nil
}

func createMetricsExporter(ctx context.Context, params exporter.Settings, config component.Config) (exporter.Metrics, error) {
	cfg, err := checkAndCastConfig(config)
	if err != nil {
		return nil, err
	}
	e := newOCIExporter(cfg, "metrics", params)
	metricsExporter, err := exporterhelper.NewMetrics(ctx, params, config, e.ConsumeMetrics,
		exporterhelper.WithStart(e.start),
		exporterhelper.WithCapabilities(e.Capabilities()),
		exporterhelper.WithQueue(queueSettings(cfg)),
		exporterhelper.WithRetry(cfg.BackOffConfig),
		exporterhelper.WithTimeout(cfg.TimeoutSettings),
	)
	if err != nil {
		return nil, err
	}
	routingKeys := cfg.ResourceAttrsToOCI.routingKeys()
	if len(routingKeys) == 0 {
		return metricsExporter, nil
	}
	return &baseMetricsExporter{
		Component: metricsExporter,
		Metrics: batchperresourceattr.NewMultiBatchPerResourceMetrics(
			routingKeys,
			metricsExporter,
			batchperresourceattr.WithMetadataInjection(),
		),
	}, nil
}

func createTracesExporter(ctx context.Context, params exporter.Settings, config component.Config) (exporter.Traces, error) {
	cfg, err := checkAndCastConfig(config)
	if err != nil {
		return nil, err
	}
	e := newOCIExporter(cfg, "traces", params)
	tracesExporter, err := exporterhelper.NewTraces(ctx, params, config, e.ConsumeTraces,
		exporterhelper.WithStart(e.start),
		exporterhelper.WithCapabilities(e.Capabilities()),
		exporterhelper.WithQueue(queueSettings(cfg)),
		exporterhelper.WithRetry(cfg.BackOffConfig),
		exporterhelper.WithTimeout(cfg.TimeoutSettings),
	)
	if err != nil {
		return nil, err
	}
	routingKeys := cfg.ResourceAttrsToOCI.routingKeys()
	if len(routingKeys) == 0 {
		return tracesExporter, nil
	}
	return &baseTracesExporter{
		Component: tracesExporter,
		Traces: batchperresourceattr.NewMultiBatchPerResourceTraces(
			routingKeys,
			tracesExporter,
			batchperresourceattr.WithMetadataInjection(),
		),
	}, nil
}

// routingKeys returns the resource attribute keys that select the bucket and prefix. Each request is split so
// that all its resources share the same values for these keys, because the upload takes them from the first
// resource.
func (r ResourceAttrsToOCI) routingKeys() []string {
	var keys []string
	for _, k := range []string{r.Bucket, r.Prefix} {
		if k != "" && !containsFold(keys, k) {
			keys = append(keys, k)
		}
	}
	return keys
}

// queueSettings returns the queue settings to use. When batching is enabled and the bucket or prefix comes
// from resource attributes, the batcher must also partition by those keys, or it merges requests that were
// split per bucket and prefix back into one, and the merged request is uploaded under the first resource's
// bucket and prefix.
func queueSettings(cfg *Config) configoptional.Optional[exporterhelper.QueueBatchConfig] {
	qs := cfg.QueueSettings
	routingKeys := cfg.ResourceAttrsToOCI.routingKeys()
	if len(routingKeys) == 0 || !qs.HasValue() || !qs.Get().Batch.HasValue() {
		return qs
	}
	qCopy := *qs.Get()
	bCopy := *qCopy.Batch.Get()
	keys := append([]string(nil), bCopy.Partition.MetadataKeys...)
	for _, k := range routingKeys {
		if !containsFold(keys, k) {
			keys = append(keys, k)
		}
	}
	bCopy.Partition.MetadataKeys = keys
	qCopy.Batch = configoptional.Some(bCopy)
	return configoptional.Some(qCopy)
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

func checkAndCastConfig(c component.Config) (*Config, error) {
	cfg, ok := c.(*Config)
	if !ok {
		return nil, errors.New("config structure is not of type *ociobjectstorageexporter.Config")
	}
	return cfg, nil
}
