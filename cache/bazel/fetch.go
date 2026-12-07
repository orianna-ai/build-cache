package bazel

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"strings"

	"github.com/buildbarn/bb-remote-asset/pkg/fetch"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	assetv1 "github.com/bazelbuild/remote-apis/build/bazel/remote/asset/v1"
	executionv2 "github.com/bazelbuild/remote-apis/build/bazel/remote/execution/v2"
)

// fetchService serves the Remote Asset API's `Fetch`, which Bazel downloads the files of external
// repositories through. A download whose SHA-256 checksum Bazel knows, and that's stored, is
// answered without a request to where the file is published. Anything else is downloaded, checked
// and stored by Buildbarn's fetcher, so a download without a checksum is fetched every time, as
// Bazel does itself.
type fetchService struct {
	assetv1.UnimplementedFetchServer
	*Cache

	// fetcher downloads a file and stores it as a blob.
	fetcher fetch.Fetcher
}

func (f *fetchService) FetchBlob(
	ctx context.Context,
	request *assetv1.FetchBlobRequest,
) (*assetv1.FetchBlobResponse, error) {
	if hash, ok := sha256Checksum(request); ok {
		if size, err := f.Store.Stat(ctx, blobKey(hash)); err == nil {
			return &assetv1.FetchBlobResponse{
				Status:     status.New(codes.OK, "").Proto(),
				Uri:        request.GetUris()[0],
				Qualifiers: request.GetQualifiers(),
				BlobDigest: &executionv2.Digest{Hash: hash, SizeBytes: size},
			}, nil
		}
	}

	return f.fetcher.FetchBlob(ctx, request)
}

// sha256Checksum is the SHA-256 hash a request says its download has, in hex, which is the name of
// the blob the download is stored as. Bazel sends a checksum as `sha256-` and the hash in base64.
func sha256Checksum(request *assetv1.FetchBlobRequest) (string, bool) {
	if len(request.GetUris()) == 0 {
		return "", false
	}

	for _, qualifier := range request.GetQualifiers() {
		encoded, ok := strings.CutPrefix(qualifier.GetValue(), "sha256-")
		if qualifier.GetName() != "checksum.sri" || !ok {
			continue
		}

		hash, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(hash) != 32 {
			return "", false
		}

		return hex.EncodeToString(hash), true
	}

	return "", false
}
