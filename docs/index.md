# otelcol-oci

An OpenTelemetry Collector build with an OCI Object Storage exporter, made with
[ocb](https://github.com/open-telemetry/opentelemetry-collector/tree/main/cmd/builder).

## What is in it

- `exporter/ociobjectstorageexporter`: writes traces, metrics and logs to a bucket, one object per export, with the
  key layout and file names of the `awss3` exporter. Own Go module, laid out as a component of
  opentelemetry-collector-contrib so it can be proposed there unchanged but for its module path.
- `distro`: the ocb manifest and the Dockerfile. The collector carries the OTLP receiver, the batch and memory limiter
  processors, the health check extension, the debug exporter and the exporter above.

The exporter's README has the configuration and the authentication choices. The collector's version is
`otelcol_version` in `distro/manifest.yaml`; the Dockerfile and CI both build with it.

## Why not `awss3`

OCI's S3-compatible API needs SigV4 with a customer secret key and does not accept a resource principal, so `awss3`
reached Object Storage through an `rclone serve s3` sidecar that signed with the pod's resource principal. This
exporter signs its own requests with the OCI SDK, so the sidecar is not needed.

## Working on it

```
cd exporter/ociobjectstorageexporter
go test -race ./...
go tool mdatagen metadata.yaml     # after changing metadata.yaml
cd ../../distro && go run go.opentelemetry.io/collector/cmd/builder@v$(sed -n 's/^ *otelcol_version: *//p' manifest.yaml) --config manifest.yaml
```

## Keeping it current

There is no upstream to rebase onto: this is our own code plus the collector's modules, so it is kept current by
Renovate (weekly, from `scheduled.yml`, and nothing automerges).

- **OpenTelemetry modules** (`go.opentelemetry.io/collector/**`, contrib, `go.opentelemetry.io/otel/**`) come as one PR
  so the exporter's `go.mod` and `distro/manifest.yaml` never name different collector versions. If a PR only moves
  one of them, fix it before merging: the manifest's `otelcol_version` is what the Dockerfile and CI build with.
- **The OCI SDK** comes as one PR a week (before 6am on Wednesday), since it releases most weekdays.
- **Workflow pins** come from the fleet's presets.

After merging, `cd.yml` builds the arm64 image and pushes it to the public `otelcol-oci` OCIR repository, and its
`trigger-bump` job dispatches `bump-image-pin` (source `otelcol-oci`) so docker-apps opens the pin PR for
`iad.ocir.io/tnoff/otelcol-oci` in `images/kustomization.yaml`. Merge that PR to deploy it (if none appears, bump
`newTag` by hand), and watch the archiver after the roll (the monitoring TechDocs page "Keeping the OCI forks current" has the checks). The
collector's `batch` processor is deprecated and logs a warning at start-up; moving to exporter-level batching is a
known piece of work.

## Proposing it to contrib

The component directory is self-contained. For a contrib PR: copy `exporter/ociobjectstorageexporter`, rename the
module path to `github.com/open-telemetry/opentelemetry-collector-contrib/exporter/ociobjectstorageexporter`, add the
component to `versions.yaml` and the CODEOWNERS file, add a `.chloggen` entry, and set `distributions: [contrib]` in
`metadata.yaml`.
