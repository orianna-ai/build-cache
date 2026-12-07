package bazel

import (
	"context"

	"github.com/buildbarn/bb-remote-asset/pkg/fetch"

	assetv1 "github.com/bazelbuild/remote-apis/build/bazel/remote/asset/v1"
)

// fetchService serves the Remote Asset API's `Fetch`, which Bazel downloads the files of external
// repositories through, with one of Buildbarn's fetchers. It exists because gRPC only registers a
// service that embeds the unimplemented one.
type fetchService struct {
	assetv1.UnimplementedFetchServer

	fetcher fetch.Fetcher
}

func (f *fetchService) FetchBlob(
	ctx context.Context,
	request *assetv1.FetchBlobRequest,
) (*assetv1.FetchBlobResponse, error) {
	return f.fetcher.FetchBlob(ctx, request)
}
