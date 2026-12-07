package bazel

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"golang.org/x/sync/errgroup"

	executionv2 "github.com/bazelbuild/remote-apis/build/bazel/remote/execution/v2"

	"github.com/orianna-ai/build-cache/store"
)

// findMissingConcurrency is how many blobs of one `FindMissingBlobs` are looked up in the store at
// a time. Bazel asks about the outputs of many actions in one request.
const findMissingConcurrency = 32

// casService serves `ContentAddressableStorage`, the store of blobs named for their hashes. Bazel
// only asks it which blobs are missing: it sends and reads the blobs themselves over `ByteStream`.
type casService struct {
	executionv2.UnimplementedContentAddressableStorageServer
	*Cache
}

// FindMissingBlobs answers with the blobs that aren't stored, so that Bazel uploads them. A blob
// the store fails to look up is answered as missing.
func (c *casService) FindMissingBlobs(
	ctx context.Context,
	request *executionv2.FindMissingBlobsRequest,
) (*executionv2.FindMissingBlobsResponse, error) {
	var (
		mutex   sync.Mutex
		missing []*executionv2.Digest
	)

	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(findMissingConcurrency)

	for _, digest := range request.GetBlobDigests() {
		group.Go(func() error {
			if c.has(ctx, digest.GetHash()) {
				return nil
			}

			mutex.Lock()
			defer mutex.Unlock()

			missing = append(missing, digest)

			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return nil, err
	}

	return &executionv2.FindMissingBlobsResponse{MissingBlobDigests: missing}, nil
}

// has reports whether the blob with `hash` is stored.
func (c *Cache) has(ctx context.Context, hash string) bool {
	if hash == emptyHash {
		return true
	}

	if !validHash(hash) {
		return false
	}

	if _, err := c.Store.Stat(ctx, blobKey(hash)); err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			c.Logger.Warn("failed to find blob", slog.String("hash", hash), slog.Any("error", err))
		}

		return false
	}

	return true
}
