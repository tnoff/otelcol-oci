// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ociobjectstorageexporter // import "github.com/tnoff/otelcol-oci/exporter/ociobjectstorageexporter"

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/objectstorage"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configcompression"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumererror"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.uber.org/zap"

	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/xcompression"
	"github.com/tnoff/otelcol-oci/exporter/ociobjectstorageexporter/internal/upload"
)

type ociExporter struct {
	config     *Config
	signalType string
	uploader   upload.Manager
	logger     *zap.Logger
	marshaler  *marshaler

	// newUploader builds the uploader at start. Tests replace it.
	newUploader func(ctx context.Context, cfg *Config, logger *zap.Logger, signalType string, m *marshaler) (upload.Manager, error)
}

// defaultNewUploader builds the uploader of a started exporter. Tests replace it to talk to a fake endpoint.
var defaultNewUploader = newUploadManager

func newOCIExporter(config *Config, signalType string, params exporter.Settings) *ociExporter {
	return &ociExporter{
		config:      config,
		signalType:  signalType,
		logger:      params.Logger,
		newUploader: defaultNewUploader,
	}
}

func (e *ociExporter) getUploadOpts(res pcommon.Resource) *upload.UploadOptions {
	opts := &upload.UploadOptions{}
	if key := e.config.ResourceAttrsToOCI.Prefix; key != "" {
		if value, ok := res.Attributes().Get(key); ok {
			opts.OverridePrefix = value.AsString()
		}
	}
	if key := e.config.ResourceAttrsToOCI.Bucket; key != "" {
		if value, ok := res.Attributes().Get(key); ok {
			opts.OverrideBucket = value.AsString()
		}
	}
	return opts
}

func (e *ociExporter) start(ctx context.Context, _ component.Host) error {
	m, err := newMarshaler(e.config.MarshalerName)
	if err != nil {
		return err
	}
	e.marshaler = m

	up, err := e.newUploader(ctx, e.config, e.logger, e.signalType, m)
	if err != nil {
		return err
	}
	e.uploader = up
	return nil
}

func newUploadManager(ctx context.Context, cfg *Config, logger *zap.Logger, signalType string, m *marshaler) (upload.Manager, error) {
	client, namespace, err := newClient(ctx, cfg.Uploader)
	if err != nil {
		return nil, err
	}
	return buildManager(logger, client, namespace, cfg, signalType, m)
}

func (*ociExporter) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (e *ociExporter) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	if md.ResourceMetrics().Len() == 0 {
		return nil
	}
	buf, err := e.marshaler.metrics.MarshalMetrics(md)
	if err != nil {
		return consumererror.NewPermanent(err)
	}
	return e.upload(ctx, buf, md.ResourceMetrics().At(0).Resource())
}

func (e *ociExporter) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	if ld.ResourceLogs().Len() == 0 {
		return nil
	}
	buf, err := e.marshaler.logs.MarshalLogs(ld)
	if err != nil {
		return consumererror.NewPermanent(err)
	}
	return e.upload(ctx, buf, ld.ResourceLogs().At(0).Resource())
}

func (e *ociExporter) ConsumeTraces(ctx context.Context, td ptrace.Traces) error {
	if td.ResourceSpans().Len() == 0 {
		return nil
	}
	buf, err := e.marshaler.traces.MarshalTraces(td)
	if err != nil {
		return consumererror.NewPermanent(err)
	}
	return e.upload(ctx, buf, td.ResourceSpans().At(0).Resource())
}

func (e *ociExporter) upload(ctx context.Context, buf []byte, res pcommon.Resource) error {
	err := e.uploader.Upload(ctx, buf, e.getUploadOpts(res))
	if err == nil {
		return nil
	}
	// A request Object Storage refuses as malformed cannot succeed on a retry. Everything else, 401, 403 and 404
	// included, can: a resource principal token is renewed, and a policy takes a while to propagate.
	if failure, ok := common.IsServiceError(err); ok && failure.GetHTTPStatusCode() == http.StatusBadRequest {
		return consumererror.NewPermanent(err)
	}
	return err
}

func compressionContentType(c configcompression.Type, marshaled string) string {
	if !c.IsCompressed() {
		return marshaled
	}
	switch c {
	case configcompression.TypeGzip:
		return "application/gzip"
	case configcompression.TypeZstd:
		return "application/zstd"
	default:
		return "application/octet-stream"
	}
}

func buildManager(logger *zap.Logger, client objectstorage.ObjectStorageClient, namespace string, cfg *Config, signalType string, m *marshaler) (upload.Manager, error) {
	u := cfg.Uploader

	location := time.Local
	if u.PartitionTimezone != "" {
		var err error
		if location, err = time.LoadLocation(u.PartitionTimezone); err != nil {
			return nil, fmt.Errorf("invalid partition timezone: %w", err)
		}
	}

	var uniqueKeyFunc func() string
	if u.UniqueKeyFuncName == "uuidv7" {
		uniqueKeyFunc = upload.GenerateUUIDv7
	}

	opts := []upload.Option{
		upload.WithStorageTier(u.StorageTier),
		upload.WithContentType(compressionContentType(u.Compression, m.contentType)),
	}
	if u.Compression.IsCompressed() {
		writer, err := xcompression.NewWriterFactory().NewWriter(u.Compression, u.CompressionSettings)
		if err != nil {
			return nil, fmt.Errorf("create the compression writer: %w", err)
		}
		opts = append(opts, upload.WithCompressionWriter(writer))
	}

	return upload.NewManager(
		logger,
		client,
		namespace,
		u.Bucket,
		&upload.PartitionKeyBuilder{
			PartitionBasePrefix:   u.BasePrefix,
			PartitionPrefix:       u.Prefix,
			PartitionFormat:       u.PartitionFormat,
			PartitionTimeLocation: location,
			FilePrefix:            u.FilePrefix,
			FileFormat:            m.format,
			Metadata:              signalType,
			Compression:           u.Compression,
			UniqueKeyFunc:         uniqueKeyFunc,
		},
		opts...,
	), nil
}
