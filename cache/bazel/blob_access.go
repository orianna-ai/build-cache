package bazel

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/bazelbuild/remote-apis/build/bazel/semver"
	"github.com/buildbarn/bb-storage/pkg/blobstore"
	"github.com/buildbarn/bb-storage/pkg/blobstore/buffer"
	"github.com/buildbarn/bb-storage/pkg/blobstore/slicing"
	"github.com/buildbarn/bb-storage/pkg/digest"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	executionv2 "github.com/bazelbuild/remote-apis/build/bazel/remote/execution/v2"

	"github.com/orianna-ai/build-cache/store"
)

// findMissingConcurrency is how many entries of one `FindMissing` are looked up in the store at a
// time. Bazel asks about the outputs of many actions in one request.
const findMissingConcurrency = 32

// blobAccess is a `store.Store` as Buildbarn's `BlobAccess`, the storage its gRPC servers read and
// write. One holds the blobs and another the action results, which differ in where an entry is
// kept, how what's read is checked and what the cache says it can do.
type blobAccess struct {
	store  store.Store
	logger *slog.Logger

	// key is where the store keeps the entry with a hash.
	key func(hash string) string

	// buffers wraps an entry read from the store in the check its kind needs: a blob must hash to
	// its name, and an action result must parse.
	buffers blobstore.ReadBufferFactory

	// capabilities is what this part of the cache tells Bazel it can do.
	capabilities *executionv2.CacheCapabilities
}

// GetCapabilities answers with this part of the cache's capabilities, which Buildbarn merges with
// the other part's.
func (b *blobAccess) GetCapabilities(
	ctx context.Context,
	instanceName digest.InstanceName,
) (*executionv2.ServerCapabilities, error) {
	return &executionv2.ServerCapabilities{
		CacheCapabilities: b.capabilities,
		LowApiVersion:     &semver.SemVer{Major: 2},
		HighApiVersion:    &semver.SemVer{Major: 2, Minor: 3},
	}, nil
}

// Get reads the entry named by `digest`. An entry the store fails to read is a miss, so the build
// does the work rather than fail. An entry that fails its check is deleted, so it's stored again.
func (b *blobAccess) Get(ctx context.Context, digest digest.Digest) buffer.Buffer {
	key, err := b.keyOf(digest)
	if err != nil {
		return buffer.NewBufferFromError(err)
	}

	body, _, err := b.store.Get(ctx, key)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			b.logger.Warn("failed to get entry", slog.String("key", key), slog.Any("error", err))
		}

		return buffer.NewBufferFromError(status.Error(codes.NotFound, "not found"))
	}

	return b.buffers.NewBufferFromReader(digest, body, func(valid bool) {
		if valid {
			return
		}

		if err := b.store.Delete(context.WithoutCancel(ctx), key); err != nil {
			b.logger.Warn("failed to delete corrupt entry", slog.String("key", key), slog.Any("error", err))
		}
	})
}

// GetFromComposite reads part of a larger blob, which only Buildbarn's own workers ask for.
func (b *blobAccess) GetFromComposite(
	ctx context.Context,
	parentDigest digest.Digest,
	childDigest digest.Digest,
	slicer slicing.BlobSlicer,
) buffer.Buffer {
	return buffer.NewBufferFromError(status.Error(codes.Unimplemented, "composite blobs aren't supported"))
}

// Put stores `body` as the entry named by `digest`. Reading `body` fails if a blob doesn't hash to
// its name, and the store keeps nothing of a body it couldn't read to its end.
func (b *blobAccess) Put(ctx context.Context, digest digest.Digest, body buffer.Buffer) error {
	key, err := b.keyOf(digest)
	if err != nil {
		body.Discard()
		return err
	}

	size, err := body.GetSizeBytes()
	if err != nil {
		body.Discard()
		return err
	}

	reader := body.ToReader()
	defer reader.Close()

	if err := b.store.Put(ctx, key, reader, size); err != nil {
		if status.Code(err) == codes.InvalidArgument {
			return err
		}

		return status.Error(codes.Unavailable, err.Error())
	}

	return nil
}

// FindMissing answers with the entries that aren't stored, so that Bazel uploads them. An entry the
// store fails to look up is answered as missing.
func (b *blobAccess) FindMissing(ctx context.Context, digests digest.Set) (digest.Set, error) {
	var mutex sync.Mutex

	missing := digest.NewSetBuilder(digests.Length())

	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(findMissingConcurrency)

	for _, entry := range digests.Items() {
		group.Go(func() error {
			key, err := b.keyOf(entry)
			if err != nil {
				return err
			}

			if _, err := b.store.Stat(ctx, key); err == nil {
				return nil
			} else if !errors.Is(err, store.ErrNotFound) {
				b.logger.Warn("failed to find entry", slog.String("key", key), slog.Any("error", err))
			}

			mutex.Lock()
			defer mutex.Unlock()

			missing.Add(entry)

			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return digest.EmptySet, err
	}

	return missing.Build(), nil
}

// keyOf is where the store keeps the entry named by `digest`, which must be a SHA-256 digest: it's
// the only kind the cache tells Bazel it takes, and the only kind the HTTP cache stores.
func (b *blobAccess) keyOf(digest digest.Digest) (string, error) {
	if digest.GetDigestFunction().GetEnumValue() != executionv2.DigestFunction_SHA256 {
		return "", status.Errorf(codes.InvalidArgument, "%s is not a SHA-256 digest", digest)
	}

	return b.key(digest.GetHashString()), nil
}
