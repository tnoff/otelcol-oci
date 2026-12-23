# Builds the collector of distro/manifest.yaml with ocb, for the architecture the build runs on (arm64: the cluster
# is OKE Ampere A1, and the default runner is arm64). The build context is the repository root, because the manifest
# points at the exporter module next to it.
ARG GO_VERSION=1.26.12

FROM golang:${GO_VERSION} AS build
ARG REVISION=unknown
COPY . /src
WORKDIR /src/distro
# The builder version is the collector version in the manifest, so the two cannot drift.
RUN OCB_VERSION="v$(sed -n 's/^ *otelcol_version: *//p' manifest.yaml)" \
 && CGO_ENABLED=0 go run go.opentelemetry.io/collector/cmd/builder@${OCB_VERSION} \
      --config manifest.yaml --output-path /out \
 && mv /out/otelcol-oci /otelcol-oci

FROM alpine:latest@sha256:28bd5fe8b56d1bd048e5babf5b10710ebe0bae67db86916198a6eec434943f8b AS ca-certificates
RUN apk add --update --no-cache ca-certificates

FROM gcr.io/distroless/static-debian12@sha256:d75cdd72874d4790092fcb1b058493ecf6bb5bf2b2b897045b00ff01d91843f2

COPY --from=build /otelcol-oci /otelcol-oci
COPY --from=ca-certificates /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/

USER 10001:10001

ENTRYPOINT ["/otelcol-oci"]
CMD ["--config=/etc/otelcol-oci/config.yaml"]

ARG REVISION
LABEL org.opencontainers.image.title="otelcol-oci" \
      org.opencontainers.image.source="https://github.com/tnoff/otelcol-oci" \
      org.opencontainers.image.revision="${REVISION}"
