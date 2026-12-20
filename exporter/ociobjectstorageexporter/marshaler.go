// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ociobjectstorageexporter // import "github.com/tnoff/otelcol-oci/exporter/ociobjectstorageexporter"

import (
	"fmt"

	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

type marshaler struct {
	logs    plog.Marshaler
	metrics pmetric.Marshaler
	traces  ptrace.Marshaler
	// format is the file extension of the encoding, without the dot.
	format string
	// contentType is the content type of the encoded data before compression.
	contentType string
}

func newMarshaler(t MarshalerType) (*marshaler, error) {
	switch t {
	case OtlpProtobuf:
		return &marshaler{
			logs:        &plog.ProtoMarshaler{},
			metrics:     &pmetric.ProtoMarshaler{},
			traces:      &ptrace.ProtoMarshaler{},
			format:      "binpb",
			contentType: "application/x-protobuf",
		}, nil
	case OtlpJSON:
		return &marshaler{
			logs:        &plog.JSONMarshaler{},
			metrics:     &pmetric.JSONMarshaler{},
			traces:      &ptrace.JSONMarshaler{},
			format:      "json",
			contentType: "application/json",
		}, nil
	default:
		return nil, fmt.Errorf("unknown marshaler %q", t)
	}
}
