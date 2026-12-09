package bazel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"

	"github.com/bazelbuild/remote-apis/build/bazel/semver"
	"github.com/buildbarn/bb-storage/pkg/blobstore"
	"github.com/buildbarn/bb-storage/pkg/blobstore/coder"
	"github.com/buildbarn/bb-storage/pkg/digest"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	executionv2 "github.com/bazelbuild/remote-apis/build/bazel/remote/execution/v2"

	"github.com/orianna-ai/build-cache/store"
)

// findMissingConcurrency is how many entries of one `FindMissing` are looked up at a time.
const findMissingConcurrency = 32

// blobAccess is a `store.Store` as Buildbarn's `BlobAccess`, the storage its gRPC servers read and
// write. Every entry is small enough to hold in memory, because Buildbarn splits a large blob into
// chunks.
type blobAccess[T any] struct {
	blobstore.NonPrefetchingBlobAccess

	store  store.Store
	logger *slog.Logger

	prefix string

	coder coder.Coder[T, []byte]

	capabilities *executionv2.CacheCapabilities
}

// GetCapabilities tells Bazel what the cache supports, and that it speaks API versions 2.0 to 2.3.
func (b *blobAccess[T]) GetCapabilities(
	ctx context.Context,
	instanceName digest.InstanceName,
) (*executionv2.ServerCapabilities, error) {
	return &executionv2.ServerCapabilities{
		CacheCapabilities: b.capabilities,
		LowApiVersion:     &semver.SemVer{Major: 2},
		HighApiVersion:    &semver.SemVer{Major: 2, Minor: 3},
	}, nil
}

// Get treats an entry the store fails to read as a miss, so the build does the work rather than
// fail, and deletes one that isn't what its name says.
func (b *blobAccess[T]) Get(ctx context.Context, digest digest.Digest) (T, error) {
	var none T

	key, err := b.key(digest)
	if err != nil {
		return none, err
	}

	data, err := b.read(ctx, key)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			b.logger.Warn("failed to get entry", slog.String("key", key), slog.Any("error", err))
		}

		return none, status.Error(codes.NotFound, "not found")
	}

	value, err := b.coder.Decode(data, digest)
	if err != nil {
		b.logger.Warn("deleting corrupt entry", slog.String("key", key), slog.Any("error", err))

		if err := b.store.Delete(ctx, key); err != nil {
			b.logger.Warn("failed to delete corrupt entry", slog.String("key", key), slog.Any("error", err))
		}

		return none, status.Error(codes.NotFound, "not found")
	}

	return value, nil
}

// Put stores `value` under its digest, and reports a store that fails as unavailable.
func (b *blobAccess[T]) Put(ctx context.Context, digest digest.Digest, value T) error {
	key, err := b.key(digest)
	if err != nil {
		return err
	}

	data, err := b.coder.Encode(value, digest)
	if err != nil {
		return err
	}

	if err := b.store.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
		return status.Error(codes.Unavailable, err.Error())
	}

	return nil
}

// FindMissing answers an entry the store fails to look up as missing.
func (b *blobAccess[T]) FindMissing(ctx context.Context, digests digest.Set) (digest.Set, error) {
	var mutex sync.Mutex

	missing := digest.NewSetBuilder(digests.Length())

	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(findMissingConcurrency)

	for _, entry := range digests.Items() {
		group.Go(func() error {
			key, err := b.key(entry)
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

// key is the key `digest` is stored under. It only takes SHA-256, the one digest the cache offers.
func (b *blobAccess[T]) key(digest digest.Digest) (string, error) {
	if digest.GetDigestFunction().GetEnumValue() != executionv2.DigestFunction_SHA256 {
		return "", status.Errorf(codes.InvalidArgument, "%s is not a SHA-256 digest", digest)
	}

	return b.prefix + digest.GetHashString(), nil
}

// read reads the whole entry at `key`.
func (b *blobAccess[T]) read(ctx context.Context, key string) ([]byte, error) {
	body, _, err := b.store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer body.Close()

	return io.ReadAll(body)
}
