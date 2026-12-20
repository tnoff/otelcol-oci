// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package upload // import "github.com/tnoff/otelcol-oci/exporter/ociobjectstorageexporter/internal/upload"

import (
	"math/rand/v2"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/itchyny/timefmt-go"
	"go.opentelemetry.io/collector/config/configcompression"
)

var compressionFileExtensions = map[configcompression.Type]string{
	configcompression.TypeGzip:         ".gz",
	configcompression.TypeZstd:         ".zst",
	configcompression.TypeZlib:         ".zlib",
	configcompression.TypeDeflate:      ".deflate",
	configcompression.TypeSnappy:       ".snappy",
	configcompression.TypeSnappyFramed: ".snappy",
	configcompression.TypeLz4:          ".lz4",
}

// PartitionKeyBuilder builds the key of an object:
//
//	<base prefix>/<prefix>/<partition>/<file prefix><signal>_<unique>.<format><compression>
//
// The layout is the one the awss3 exporter writes, so a bucket can move from one exporter to the other.
type PartitionKeyBuilder struct {
	// PartitionBasePrefix is the root key (directory) prefix.
	PartitionBasePrefix string
	// PartitionPrefix is the key (directory) prefix below PartitionBasePrefix.
	PartitionPrefix string
	// PartitionFormat separates values into time buckets, in strftime format.
	PartitionFormat string
	// PartitionTimeLocation is the timezone of the partition time. Defaults to the local time location.
	PartitionTimeLocation *time.Location
	// FilePrefix is put in front of the file name.
	FilePrefix string
	// FileFormat is the extension of the encoding, without the dot.
	FileFormat string
	// Metadata is the signal: "metrics", "traces" or "logs".
	Metadata string
	// Compression is the algorithm applied to the data. It sets the file extension.
	Compression configcompression.Type
	// UniqueKeyFunc replaces the random number in the file name. If it returns an empty string the random
	// number is used, so an upload is never blocked.
	UniqueKeyFunc func() string
}

// Build returns the key of an object written at ts. A non-empty overridePrefix replaces PartitionPrefix.
func (pki *PartitionKeyBuilder) Build(ts time.Time, overridePrefix string) string {
	return path.Join(pki.bucketKeyPrefix(ts, overridePrefix), pki.fileName())
}

func (pki *PartitionKeyBuilder) bucketKeyPrefix(ts time.Time, overridePrefix string) string {
	prefix := pki.PartitionPrefix
	if overridePrefix != "" {
		prefix = overridePrefix
	}

	var pathParts []string
	if pki.PartitionBasePrefix != "" {
		pathParts = append(pathParts, pki.PartitionBasePrefix)
	}
	if prefix != "" {
		pathParts = append(pathParts, prefix)
	}

	location := pki.PartitionTimeLocation
	if location == nil {
		location = time.Local
	}
	pathParts = append(pathParts, timefmt.Format(ts.In(location), pki.PartitionFormat))
	return strings.Join(pathParts, "/")
}

func (pki *PartitionKeyBuilder) fileName() string {
	var suffix string
	if pki.FileFormat != "" {
		suffix = "." + pki.FileFormat
	}
	suffix += compressionFileExtensions[pki.Compression]
	return pki.FilePrefix + pki.Metadata + "_" + pki.uniqueKey() + suffix
}

func (pki *PartitionKeyBuilder) uniqueKey() string {
	if pki.UniqueKeyFunc != nil {
		if k := pki.UniqueKeyFunc(); k != "" {
			return k
		}
	}
	return randInt()
}

// GenerateUUIDv7 returns a UUID version 7, or an empty string if one cannot be made.
func GenerateUUIDv7() string {
	id, err := uuid.NewV7()
	if err != nil {
		return ""
	}
	return id.String()
}

func randInt() string {
	// The same uniqueness algorithm as the awss3 exporter, to avoid collisions across instances.
	const (
		uniqueValues = 999999999
		minOffset    = 100000000
	)
	return strconv.Itoa(minOffset + rand.IntN(uniqueValues-minOffset))
}
