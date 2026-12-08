package bazel

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/buildbarn/bb-remote-asset/pkg/fetch"
	"github.com/buildbarn/bb-remote-asset/pkg/proto/asset"
	"github.com/buildbarn/bb-remote-asset/pkg/storage"
	"github.com/buildbarn/bb-storage/pkg/auth"
	"github.com/buildbarn/bb-storage/pkg/blobstore"
	"github.com/buildbarn/bb-storage/pkg/blobstore/chunk"
	"github.com/buildbarn/bb-storage/pkg/blobstore/coder"
	"github.com/buildbarn/bb-storage/pkg/blobstore/grpcservers"
	"github.com/buildbarn/bb-storage/pkg/capabilities"
	"github.com/buildbarn/bb-storage/pkg/cas"
	"github.com/buildbarn/bb-storage/pkg/clock"
	"github.com/buildbarn/bb-storage/pkg/digest"
	"github.com/buildbarn/bb-storage/pkg/eviction"
	"github.com/buildbarn/bb-storage/pkg/zstd"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/logging"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/recovery"
	klauspost "github.com/klauspost/compress/zstd"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/genproto/googleapis/bytestream"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"

	assetv1 "github.com/bazelbuild/remote-apis/build/bazel/remote/asset/v1"
	executionv2 "github.com/bazelbuild/remote-apis/build/bazel/remote/execution/v2"

	"github.com/orianna-ai/build-cache/store"
)

// maximumMessageSize is gRPC's own default limit.
const maximumMessageSize = 4 * 1024 * 1024

// minimumChunkSize is the size Buildbarn splits a blob into chunks from: a blob of up to twice this
// is stored as one entry, and a larger one as chunks of between this and twice this.
const minimumChunkSize = 1024 * 1024

// existenceCacheSize and existenceCacheDuration are how many entries the cache remembers are stored,
// and for how long, before it asks the store again. Bazel asks about the same outputs over and
// over, and each answer is otherwise a request to the store.
const (
	existenceCacheSize     = 100_000
	existenceCacheDuration = 5 * time.Minute
)

// maximumChunkCount makes the largest blob about 100 GB.
const maximumChunkCount = 100_000

// Cache is a Bazel remote cache and remote downloader over gRPC, built from Buildbarn's services.
// Bazel only uses a remote downloader with a gRPC cache, which is why the HTTP cache can't serve
// downloads. A download with a checksum is made once, then answered from the store.
type Cache struct {
	// Client defaults to `http.DefaultClient`.
	Client *http.Client

	Logger *slog.Logger

	// Store keeps entries under `bazel/`, apart from what the HTTP cache keeps for `/bazel`.
	Store store.Store
}

// Serve answers gRPC requests on `listener` until `ctx` is done, then waits for the requests in
// flight to finish.
func (c *Cache) Serve(ctx context.Context, listener net.Listener) error {
	logger := logging.LoggerFunc(func(ctx context.Context, level logging.Level, msg string, fields ...any) {
		c.Logger.Log(ctx, slog.Level(level), msg, fields...)
	})

	options := []logging.Option{
		logging.WithLevels(func(code codes.Code) logging.Level {
			if code == codes.OK || code == codes.NotFound {
				return logging.LevelDebug
			}

			return logging.DefaultServerCodeToLevel(code)
		}),
		logging.WithLogOnEvents(logging.FinishCall),
	}

	server := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.ChainUnaryInterceptor(
			logging.UnaryServerInterceptor(logger, options...),
			recovery.UnaryServerInterceptor(),
		),
		grpc.ChainStreamInterceptor(
			logging.StreamServerInterceptor(logger, options...),
			recovery.StreamServerInterceptor(),
		),
	)

	chunks := &blobAccess[*chunk.Chunk]{
		store:  c.Store,
		logger: c.Logger,
		prefix: "bazel/chunks/",
		coder:  coder.NewChunkCoder(),
		capabilities: &executionv2.CacheCapabilities{
			DigestFunctions:             []executionv2.DigestFunction_Value{executionv2.DigestFunction_SHA256},
			SymlinkAbsolutePathStrategy: executionv2.SymlinkAbsolutePathStrategy_ALLOWED,
			SupportedCompressors:        []executionv2.Compressor_Value{executionv2.Compressor_ZSTD},
			SplitBlobSupport:            true,
			SpliceBlobSupport:           true,
			RepMaxCdcParams: &executionv2.RepMaxCdcParams{
				MinChunkSizeBytes: minimumChunkSize,
				HorizonSizeBytes:  8 * minimumChunkSize,
			},
		},
	}

	mappings := &blobAccess[chunk.Mapping]{
		store:  c.Store,
		logger: c.Logger,
		prefix: "bazel/mappings/",
		coder:  coder.NewChunkMappingCoder(false),
	}

	actions := &blobAccess[*executionv2.ActionResult]{
		store:  c.Store,
		logger: c.Logger,
		prefix: "bazel/actions/",
		coder:  coder.NewProtoCoder[executionv2.ActionResult](),
		capabilities: &executionv2.CacheCapabilities{
			ActionCacheUpdateCapabilities: &executionv2.ActionCacheUpdateCapabilities{UpdateEnabled: true},
		},
	}

	assets := &blobAccess[*asset.Asset]{
		store:  c.Store,
		logger: c.Logger,
		prefix: "bazel/assets/",
		coder:  coder.NewProtoCoder[asset.Asset](),
	}

	client := c.Client
	if client == nil {
		client = http.DefaultClient
	}

	compression := zstd.NewUnboundedPool(
		[]klauspost.EOption{klauspost.WithEncoderConcurrency(1)},
		[]klauspost.DOption{klauspost.WithDecoderConcurrency(1)},
	)

	provider := capabilities.NewMergingProvider([]capabilities.Provider{chunks, actions})
	chunking := capabilities.NewBaseCDCParametersFetcher(chunks)

	storedChunks := blobstore.NewExistenceCachingBlobAccess[*chunk.Chunk](chunks, newExistenceCache())
	storedMappings := blobstore.NewExistenceCachingBlobAccess[chunk.Mapping](mappings, newExistenceCache())
	blobs := cas.NewReaderPutter(storedChunks, storedMappings)
	anyone := auth.NewStaticAuthorizer(func(digest.InstanceName) bool { return true })

	executionv2.RegisterCapabilitiesServer(server, capabilities.NewServer(provider))
	executionv2.RegisterActionCacheServer(server, grpcservers.NewActionCacheServer(actions))
	executionv2.RegisterContentAddressableStorageServer(
		server,
		grpcservers.NewContentAddressableStorageServer(
			storedChunks, storedMappings, chunking, blobs, anyone, anyone, maximumMessageSize, maximumChunkCount,
		),
	)
	bytestream.RegisterByteStreamServer(
		server,
		grpcservers.NewByteStreamServer(storedChunks, storedMappings, chunking, compression, blobs),
	)
	assetv1.RegisterFetchServer(server, &fetchService{
		fetcher: fetch.NewCachingFetcher(
			fetch.NewHTTPFetcher(client, blobs, chunking),
			storage.NewBlobAccessAssetStore(assets),
		),
	})

	go func() {
		<-ctx.Done()
		server.GracefulStop()
	}()

	return server.Serve(listener)
}

func newExistenceCache() *digest.ExistenceCache {
	return digest.NewExistenceCache(
		clock.SystemClock,
		digest.KeyWithoutInstance,
		existenceCacheSize,
		existenceCacheDuration,
		eviction.NewLRUSet[string](),
	)
}
