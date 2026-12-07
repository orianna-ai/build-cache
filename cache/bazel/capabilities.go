package bazel

import (
	"context"

	executionv2 "github.com/bazelbuild/remote-apis/build/bazel/remote/execution/v2"
	"github.com/bazelbuild/remote-apis/build/bazel/semver"
)

// capabilitiesService serves `Capabilities`, which Bazel asks before anything else: a cache of
// SHA-256 digests that takes action results and sends and receives blobs as they are or compressed
// with zstd. Bazel fails a build that asks for compression from a cache that doesn't offer it.
type capabilitiesService struct {
	executionv2.UnimplementedCapabilitiesServer
}

func (c *capabilitiesService) GetCapabilities(
	ctx context.Context,
	request *executionv2.GetCapabilitiesRequest,
) (*executionv2.ServerCapabilities, error) {
	return &executionv2.ServerCapabilities{
		CacheCapabilities: &executionv2.CacheCapabilities{
			DigestFunctions:               []executionv2.DigestFunction_Value{executionv2.DigestFunction_SHA256},
			ActionCacheUpdateCapabilities: &executionv2.ActionCacheUpdateCapabilities{UpdateEnabled: true},
			SymlinkAbsolutePathStrategy:   executionv2.SymlinkAbsolutePathStrategy_ALLOWED,
			SupportedCompressors:          []executionv2.Compressor_Value{executionv2.Compressor_ZSTD},
		},
		LowApiVersion:  &semver.SemVer{Major: 2},
		HighApiVersion: &semver.SemVer{Major: 2, Minor: 3},
	}, nil
}
