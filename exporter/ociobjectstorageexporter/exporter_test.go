// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ociobjectstorageexporter

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configcompression"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/consumer/consumererror"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.uber.org/zap"

	"github.com/tnoff/otelcol-oci/exporter/ociobjectstorageexporter/internal/upload"
)

// withFake makes every exporter built after it talk to fake, signing with a throwaway key.
func withFake(t *testing.T, fake *fakeObjectStorage) {
	t.Helper()
	provider := testProvider(t)
	previous := defaultNewUploader
	defaultNewUploader = func(ctx context.Context, cfg *Config, logger *zap.Logger, signal string, m *marshaler) (upload.Manager, error) {
		u := cfg.Uploader
		u.Endpoint = fake.URL
		client, namespace, err := newClientWithProvider(ctx, u, provider)
		if err != nil {
			return nil, err
		}
		return buildManager(logger, client, namespace, cfg, signal, m)
	}
	t.Cleanup(func() { defaultNewUploader = previous })
}

func testConfig() *Config {
	cfg := createDefaultConfig().(*Config)
	cfg.Uploader.Region = "us-sanjose-1"
	cfg.Uploader.Namespace = "tnoff"
	cfg.Uploader.Bucket = "telemetry_archive"
	cfg.Uploader.Auth = AuthResourcePrincipal
	cfg.Uploader.PartitionTimezone = "UTC"
	cfg.BackOffConfig.Enabled = false
	// No queue: an error comes back from Consume*, which the tests below rely on.
	cfg.QueueSettings = configoptional.None[exporterhelper.QueueBatchConfig]()
	return cfg
}

func logsFor(service string, lines ...string) plog.Logs {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr("service.name", service)
	sl := rl.ScopeLogs().AppendEmpty()
	for _, line := range lines {
		sl.LogRecords().AppendEmpty().Body().SetStr(line)
	}
	return ld
}

func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(b))
	require.NoError(t, err)
	out, err := io.ReadAll(r)
	require.NoError(t, err)
	return out
}

func TestLogsRoundTrip(t *testing.T) {
	fake := newFakeObjectStorage(t, "tnoff")
	withFake(t, fake)

	cfg := testConfig()
	cfg.Uploader.BasePrefix = "logs"
	cfg.Uploader.Prefix = "unknown"
	cfg.Uploader.PartitionFormat = "year=%Y/month=%m/day=%d/hour=%H"
	cfg.Uploader.Compression = configcompression.TypeGzip
	cfg.Uploader.StorageTier = TierStandard
	cfg.ResourceAttrsToOCI.Prefix = "service.name"

	exp, err := NewFactory().CreateLogs(t.Context(), exportertest.NewNopSettings(NewFactory().Type()), cfg)
	require.NoError(t, err)
	require.NoError(t, exp.Start(t.Context(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, exp.Shutdown(context.Background())) })

	want := logsFor("discord-bot", "one", "two")
	require.NoError(t, exp.ConsumeLogs(t.Context(), want))

	objects := fake.stored()
	require.Len(t, objects, 1)
	obj := objects[0]
	assert.Equal(t, "telemetry_archive", obj.bucket)
	// logs/<service.name>/year=/month=/day=/hour=/<signal>_<9 digits>.json.gz: the key the awss3 exporter wrote.
	assert.Regexp(t, regexp.MustCompile(`^logs/discord-bot/year=\d{4}/month=\d{2}/day=\d{2}/hour=\d{2}/logs_\d{9}\.json\.gz$`), obj.key)
	assert.Equal(t, "application/gzip", obj.contentType)
	assert.Equal(t, "Standard", obj.tier)

	var got plog.JSONUnmarshaler
	decoded, err := got.UnmarshalLogs(gunzip(t, obj.body))
	require.NoError(t, err)
	assert.Equal(t, 2, decoded.LogRecordCount())
	assert.Equal(t, "one", decoded.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Body().Str())
}

func TestTracesUncompressedProto(t *testing.T) {
	fake := newFakeObjectStorage(t, "tnoff")
	withFake(t, fake)

	cfg := testConfig()
	cfg.MarshalerName = OtlpProtobuf
	cfg.Uploader.BasePrefix = "traces"

	exp, err := NewFactory().CreateTraces(t.Context(), exportertest.NewNopSettings(NewFactory().Type()), cfg)
	require.NoError(t, err)
	require.NoError(t, exp.Start(t.Context(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, exp.Shutdown(context.Background())) })

	td := ptrace.NewTraces()
	span := td.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans().AppendEmpty()
	span.SetName("op")
	require.NoError(t, exp.ConsumeTraces(t.Context(), td))

	objects := fake.stored()
	require.Len(t, objects, 1)
	assert.Regexp(t, regexp.MustCompile(`^traces/year=\d{4}/month=\d{2}/day=\d{2}/hour=\d{2}/minute=\d{2}/traces_\d{9}\.binpb$`), objects[0].key)
	assert.Equal(t, "application/x-protobuf", objects[0].contentType)

	var u ptrace.ProtoUnmarshaler
	got, err := u.UnmarshalTraces(objects[0].body)
	require.NoError(t, err)
	assert.Equal(t, "op", got.ResourceSpans().At(0).ScopeSpans().At(0).Spans().At(0).Name())
}

func TestResourceAttributesRouteTheKey(t *testing.T) {
	fake := newFakeObjectStorage(t, "tnoff")
	withFake(t, fake)

	cfg := testConfig()
	cfg.Uploader.BasePrefix = "logs"
	cfg.Uploader.Prefix = "unknown"
	cfg.Uploader.PartitionFormat = "d=%d"
	cfg.ResourceAttrsToOCI.Prefix = "service.name"
	cfg.ResourceAttrsToOCI.Bucket = "bucket"

	exp, err := NewFactory().CreateLogs(t.Context(), exportertest.NewNopSettings(NewFactory().Type()), cfg)
	require.NoError(t, err)
	require.NoError(t, exp.Start(t.Context(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, exp.Shutdown(context.Background())) })

	// Two services in one request come out as two objects, each under its own prefix.
	ld := plog.NewLogs()
	a := ld.ResourceLogs().AppendEmpty()
	a.Resource().Attributes().PutStr("service.name", "a")
	a.Resource().Attributes().PutStr("bucket", "bucket_a")
	a.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr("from a")
	b := ld.ResourceLogs().AppendEmpty()
	b.Resource().Attributes().PutStr("service.name", "b")
	b.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr("from b")
	require.NoError(t, exp.ConsumeLogs(t.Context(), ld))

	got := map[string]string{}
	for _, o := range fake.stored() {
		got[o.key[:len("logs/a")]] = o.bucket
	}
	assert.Equal(t, map[string]string{"logs/a": "bucket_a", "logs/b": "telemetry_archive"}, got)
}

func TestNamespaceLookedUpWhenNotConfigured(t *testing.T) {
	fake := newFakeObjectStorage(t, "looked-up")
	withFake(t, fake)

	cfg := testConfig()
	cfg.Uploader.Namespace = ""
	exp, err := NewFactory().CreateLogs(t.Context(), exportertest.NewNopSettings(NewFactory().Type()), cfg)
	require.NoError(t, err)
	require.NoError(t, exp.Start(t.Context(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, exp.Shutdown(context.Background())) })

	assert.Equal(t, 1, fake.namespaces)
	require.NoError(t, exp.ConsumeLogs(t.Context(), logsFor("s", "x")))
	assert.Len(t, fake.stored(), 1)
}

func TestNamespaceNotLookedUpWhenConfigured(t *testing.T) {
	fake := newFakeObjectStorage(t, "tnoff")
	withFake(t, fake)

	exp, err := NewFactory().CreateLogs(t.Context(), exportertest.NewNopSettings(NewFactory().Type()), testConfig())
	require.NoError(t, err)
	require.NoError(t, exp.Start(t.Context(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, exp.Shutdown(context.Background())) })
	assert.Zero(t, fake.namespaces, "a policy limited to one bucket cannot call GetNamespace")
}

func TestUploadErrors(t *testing.T) {
	fake := newFakeObjectStorage(t, "tnoff")
	withFake(t, fake)

	exp, err := NewFactory().CreateLogs(t.Context(), exportertest.NewNopSettings(NewFactory().Type()), testConfig())
	require.NoError(t, err)
	require.NoError(t, exp.Start(t.Context(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, exp.Shutdown(context.Background())) })

	// A refusal that can pass: the token is renewed, a policy propagates. Retried by the exporter helper.
	for _, status := range []int{401, 403, 404, 500, 503} {
		fake.setStatus(status)
		err := exp.ConsumeLogs(t.Context(), logsFor("s", "x"))
		require.Error(t, err, "status %d", status)
		assert.False(t, consumererror.IsPermanent(err), "status %d must be retried", status)
	}

	// A malformed request cannot succeed on a retry.
	fake.setStatus(400)
	err = exp.ConsumeLogs(t.Context(), logsFor("s", "x"))
	require.Error(t, err)
	assert.True(t, consumererror.IsPermanent(err))

	fake.setStatus(0)
	require.NoError(t, exp.ConsumeLogs(t.Context(), logsFor("s", "x")))
	assert.Len(t, fake.stored(), 1)
}

func TestEmptyDataIsNotUploaded(t *testing.T) {
	fake := newFakeObjectStorage(t, "tnoff")
	withFake(t, fake)

	exp, err := NewFactory().CreateLogs(t.Context(), exportertest.NewNopSettings(NewFactory().Type()), testConfig())
	require.NoError(t, err)
	require.NoError(t, exp.Start(t.Context(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, exp.Shutdown(context.Background())) })

	require.NoError(t, exp.ConsumeLogs(t.Context(), plog.NewLogs()))
	assert.Zero(t, fake.puts())
}

func TestStartFailsWithoutCredentials(t *testing.T) {
	// No fake and no override: the real provider for a resource principal needs the OCI_RESOURCE_PRINCIPAL_*
	// variables, which a test process does not have.
	t.Setenv("OCI_RESOURCE_PRINCIPAL_VERSION", "")
	cfg := testConfig()
	exp, err := NewFactory().CreateLogs(t.Context(), exportertest.NewNopSettings(NewFactory().Type()), cfg)
	require.NoError(t, err)
	err = exp.Start(t.Context(), componenttest.NewNopHost())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "resource principal")
}

func TestStartFailsOnAnUnreadableConfigFile(t *testing.T) {
	cfg := testConfig()
	cfg.Uploader.Auth = AuthConfigFile
	cfg.Uploader.ConfigFile = "testdata/does-not-exist"
	exp, err := NewFactory().CreateLogs(t.Context(), exportertest.NewNopSettings(NewFactory().Type()), cfg)
	require.NoError(t, err)
	err = exp.Start(t.Context(), componenttest.NewNopHost())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "config file")
}

func TestPartitionTimeUsesTheConfiguredZone(t *testing.T) {
	builder := &upload.PartitionKeyBuilder{
		PartitionBasePrefix:   "traces",
		PartitionPrefix:       "svc",
		PartitionFormat:       "year=%Y/month=%m/day=%d/hour=%H",
		PartitionTimeLocation: time.FixedZone("UTC-8", -8*3600),
		Metadata:              "traces",
		FileFormat:            "json",
		Compression:           configcompression.TypeGzip,
		UniqueKeyFunc:         func() string { return "482636741" },
	}
	// The existing archive key traces/audit-watch/year=2026/month=12/day=19/hour=07/traces_482636741.json.gz
	// was written for 07:34 UTC; in UTC-8 the same instant is the day before.
	ts := time.Date(2026, 12, 19, 7, 34, 55, 0, time.UTC)
	assert.Equal(t, "traces/svc/year=2026/month=12/day=18/hour=23/traces_482636741.json.gz", builder.Build(ts, ""))

	builder.PartitionTimeLocation = time.UTC
	assert.Equal(t, "traces/audit-watch/year=2026/month=12/day=19/hour=07/traces_482636741.json.gz", builder.Build(ts, "audit-watch"))
}

func TestKeyWithoutPrefixes(t *testing.T) {
	builder := &upload.PartitionKeyBuilder{
		PartitionFormat:       "d=%d",
		PartitionTimeLocation: time.UTC,
		Metadata:              "logs",
		FileFormat:            "binpb",
		FilePrefix:            "x-",
		UniqueKeyFunc:         func() string { return "" },
	}
	key := builder.Build(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), "")
	assert.Regexp(t, regexp.MustCompile(`^d=02/x-logs_\d{9}\.binpb$`), key, "an empty unique key falls back to the random number")
}

func TestUUIDv7UniqueKey(t *testing.T) {
	fake := newFakeObjectStorage(t, "tnoff")
	withFake(t, fake)
	cfg := testConfig()
	cfg.Uploader.UniqueKeyFuncName = "uuidv7"
	exp, err := NewFactory().CreateLogs(t.Context(), exportertest.NewNopSettings(NewFactory().Type()), cfg)
	require.NoError(t, err)
	require.NoError(t, exp.Start(t.Context(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, exp.Shutdown(context.Background())) })
	require.NoError(t, exp.ConsumeLogs(t.Context(), logsFor("s", "x")))
	assert.Regexp(t, `logs_[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[0-9a-f]{4}-[0-9a-f]{12}\.json$`, fake.stored()[0].key)
}

// The archiver batches in the exporter's sending queue rather than in a processor: many small requests for one
// service become one object, and two services never share one, because the routing attribute partitions the batches.
func TestSendingQueueBatchesPerService(t *testing.T) {
	fake := newFakeObjectStorage(t, "tnoff")
	withFake(t, fake)

	cfg := testConfig()
	cfg.Uploader.BasePrefix = "logs"
	cfg.Uploader.PartitionFormat = "d=%d"
	cfg.Uploader.Compression = configcompression.TypeGzip
	cfg.ResourceAttrsToOCI.Prefix = "service.name"
	queue := exporterhelper.NewDefaultQueueConfig()
	queue.QueueSize = 1000
	queue.Sizer = exporterhelper.RequestSizerTypeItems
	batch := exporterhelper.NewDefaultBatchConfig()
	batch.Sizer = exporterhelper.RequestSizerTypeItems
	batch.FlushTimeout = 300 * time.Millisecond
	batch.MinSize = 500 // never reached: the flush timeout is what ends the batch
	batch.MaxSize = 1000
	queue.Batch = configoptional.Some(batch)
	cfg.QueueSettings = configoptional.Some(queue)
	require.NoError(t, cfg.Validate())

	exp, err := NewFactory().CreateLogs(t.Context(), exportertest.NewNopSettings(NewFactory().Type()), cfg)
	require.NoError(t, err)
	require.NoError(t, exp.Start(t.Context(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, exp.Shutdown(context.Background())) })

	for _, line := range []string{"a1", "a2", "a3"} {
		require.NoError(t, exp.ConsumeLogs(t.Context(), logsFor("a", line)))
		require.NoError(t, exp.ConsumeLogs(t.Context(), logsFor("b", line)))
	}
	require.Eventually(t, func() bool { return len(fake.stored()) == 2 }, 5*time.Second, 20*time.Millisecond)
	time.Sleep(600 * time.Millisecond) // nothing else follows the two flushes
	require.Len(t, fake.stored(), 2)

	for _, o := range fake.stored() {
		service := o.key[len("logs/"):][:1]
		body := string(gunzip(t, o.body))
		for _, line := range []string{"a1", "a2", "a3"} {
			assert.Contains(t, body, `"`+line+`"`, "object for service %s", service)
		}
		assert.Contains(t, body, `"stringValue":"`+service+`"`)
	}
}

// A pod that is stopped mid-batch must not lose what the queue still holds: shutdown flushes it, however far the
// flush timeout is. (The batch processor this replaces did the same.)
func TestSendingQueueFlushesOnShutdown(t *testing.T) {
	fake := newFakeObjectStorage(t, "tnoff")
	withFake(t, fake)

	cfg := testConfig()
	cfg.Uploader.BasePrefix = "logs"
	cfg.Uploader.PartitionFormat = "d=%d"
	cfg.Uploader.Compression = configcompression.TypeGzip
	cfg.ResourceAttrsToOCI.Prefix = "service.name"
	queue := exporterhelper.NewDefaultQueueConfig()
	queue.QueueSize = 1000
	queue.Sizer = exporterhelper.RequestSizerTypeItems
	batch := exporterhelper.NewDefaultBatchConfig()
	batch.Sizer = exporterhelper.RequestSizerTypeItems
	batch.FlushTimeout = time.Hour
	batch.MinSize = 500
	batch.MaxSize = 1000
	queue.Batch = configoptional.Some(batch)
	cfg.QueueSettings = configoptional.Some(queue)

	exp, err := NewFactory().CreateLogs(t.Context(), exportertest.NewNopSettings(NewFactory().Type()), cfg)
	require.NoError(t, err)
	require.NoError(t, exp.Start(t.Context(), componenttest.NewNopHost()))

	require.NoError(t, exp.ConsumeLogs(t.Context(), logsFor("a", "pending")))
	time.Sleep(200 * time.Millisecond)
	require.Empty(t, fake.stored(), "held back until the flush timeout")

	require.NoError(t, exp.Shutdown(context.Background()))
	require.Len(t, fake.stored(), 1)
	assert.Contains(t, string(gunzip(t, fake.stored()[0].body)), `"pending"`)
}
