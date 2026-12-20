# otelcol-oci

An OpenTelemetry Collector build for OCI, and the OCI Object Storage exporter it carries.

- `exporter/ociobjectstorageexporter`: the exporter, laid out like a component of
  [opentelemetry-collector-contrib](https://github.com/open-telemetry/opentelemetry-collector-contrib) (own Go module,
  `metadata.yaml` and generated files from `mdatagen`, own tests) so it can be proposed there as it is.
- `distro`: the `ocb` manifest and Dockerfile of the collector image: the OTLP receiver, the batch and memory limiter
  processors, the health check extension and this exporter.

The motivating use is the telemetry archiver in [tnoff/docker-apps](https://github.com/tnoff/docker-apps), which wrote
to Object Storage through an `rclone serve s3` sidecar because `awss3` cannot sign with an OCI resource principal.
