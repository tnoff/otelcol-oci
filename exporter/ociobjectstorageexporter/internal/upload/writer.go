// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package upload // import "github.com/tnoff/otelcol-oci/exporter/ociobjectstorageexporter/internal/upload"

import (
	"bytes"
	"context"
	"io"
	"time"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/objectstorage"
	"go.uber.org/zap"

	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/xcompression"
)

var noRetry = common.NoRetryPolicy()

// Manager uploads one object per call.
type Manager interface {
	Upload(ctx context.Context, data []byte, opts *UploadOptions) error
}

// UploadOptions overrides parts of where an object is written.
type UploadOptions struct {
	OverrideBucket string
	OverridePrefix string
}

type ociManager struct {
	logger      *zap.Logger
	client      objectstorage.ObjectStorageClient
	namespace   string
	bucket      string
	builder     *PartitionKeyBuilder
	storageTier objectstorage.PutObjectStorageTierEnum
	contentType string
	writer      xcompression.Writer
	now         func() time.Time
}

var _ Manager = (*ociManager)(nil)

// Option configures a Manager.
type Option func(*ociManager)

// WithStorageTier sets the storage tier of the objects. Empty keeps the bucket's default.
func WithStorageTier(tier string) Option {
	return func(m *ociManager) {
		m.storageTier = objectstorage.PutObjectStorageTierEnum(tier)
	}
}

// WithCompressionWriter compresses the data before it is uploaded.
func WithCompressionWriter(w xcompression.Writer) Option {
	return func(m *ociManager) { m.writer = w }
}

// WithContentType sets the content type of the stored objects.
func WithContentType(contentType string) Option {
	return func(m *ociManager) { m.contentType = contentType }
}

// WithClock replaces the clock the partition time is taken from. For tests.
func WithClock(now func() time.Time) Option {
	return func(m *ociManager) { m.now = now }
}

// NewManager returns a Manager that writes to bucket in namespace with client.
func NewManager(logger *zap.Logger, client objectstorage.ObjectStorageClient, namespace, bucket string, builder *PartitionKeyBuilder, opts ...Option) Manager {
	m := &ociManager{
		logger:    logger,
		client:    client,
		namespace: namespace,
		bucket:    bucket,
		builder:   builder,
		now:       time.Now,
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

func (m *ociManager) Upload(ctx context.Context, data []byte, opts *UploadOptions) error {
	if len(data) == 0 {
		return nil
	}

	content, err := m.contentBuffer(data)
	if err != nil {
		return err
	}

	bucket := m.bucket
	overridePrefix := ""
	if opts != nil {
		overridePrefix = opts.OverridePrefix
		if opts.OverrideBucket != "" {
			bucket = opts.OverrideBucket
		}
	}

	key := m.builder.Build(m.now(), overridePrefix)
	req := objectstorage.PutObjectRequest{
		NamespaceName: &m.namespace,
		BucketName:    &bucket,
		ObjectName:    &key,
		PutObjectBody: io.NopCloser(bytes.NewReader(content)),
		ContentLength: common.Int64(int64(len(content))),
		// The exporter helper retries with its own backoff and gives up at its own deadline, so the SDK does not
		// retry underneath it.
		RequestMetadata: common.RequestMetadata{RetryPolicy: &noRetry},
	}
	if m.contentType != "" {
		req.ContentType = &m.contentType
	}
	if m.storageTier != "" {
		req.StorageTier = m.storageTier
	}

	m.logger.Debug("uploading object", zap.String("bucket", bucket), zap.String("key", key))
	_, err = m.client.PutObject(ctx, req)
	return err
}

func (m *ociManager) contentBuffer(raw []byte) ([]byte, error) {
	if m.writer == nil {
		return raw, nil
	}
	content := bytes.NewBuffer(nil)
	if _, err := m.writer.CompressBytes(content, raw); err != nil {
		return nil, err
	}
	return content.Bytes(), nil
}
