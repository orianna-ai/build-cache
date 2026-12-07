package bazel

import (
	"context"
	"log/slog"
	"net"
	"net/http"

	"github.com/buildbarn/bb-remote-asset/pkg/fetch"
	"github.com/buildbarn/bb-remote-asset/pkg/proto/asset"
	"github.com/buildbarn/bb-remote-asset/pkg/storage"
	"github.com/buildbarn/bb-storage/pkg/auth"
	"github.com/buildbarn/bb-storage/pkg/blobstore/chunk"
	"github.com/buildbarn/bb-storage/pkg/blobstore/coder"
	"github.com/buildbarn/bb-storage/pkg/blobstore/grpcservers"
	"github.com/buildbarn/bb-storage/pkg/capabilities"
	"github.com/buildbarn/bb-storage/pkg/cas"
	"github.com/buildbarn/bb-storage/pkg/digest"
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

// maximumMessageSize is the largest message the cache sends or takes in one piece, which is gRPC's
// own default limit.
const maximumMessageSize = 4 * 1024 * 1024

// minimumChunkSize is the size Buildbarn splits a blob into chunks from: a blob of up to twice this
// is stored as one entry, and a larger one as chunks of between this and twice this, with a list of
// them. Chunks are small enough to send in one message, and large enough that a download of a few
// hundred megabytes is a few hundred entries.
const minimumChunkSize = 1024 * 1024

// maximumChunkCount is how many chunks a blob can have, which makes the largest blob about 100 GB.
const maximumChunkCount = 100_000

// Cache is a Bazel remote cache and remote downloader, which Bazel talks to over gRPC. It's the
// part of the Remote Execution API a cache needs (`Capabilities`, `ActionCache`,
// `ContentAddressableStorage` and `ByteStream`) and the Remote Asset API's `Fetch`, which Bazel
// downloads the files of external repositories through. A download that's been made before is
// answered from the store without a request to where the file is published, so the files Bazel
// would keep in its repository cache are shared the way action outputs are. A download Bazel has
// no checksum for is made every time, because Bazel asks for that.
//
// Bazel only uses a remote downloader with a gRPC cache, and reads what it fetched from that cache,
// which is why the HTTP cache can't serve downloads.
//
// The services are Buildbarn's, from `bb-storage` and `bb-remote-asset`, reading and writing the
// store through `blobAccess`.
type Cache struct {
	// Client downloads the files Bazel asks for that aren't in the store. The default is
	// `http.DefaultClient`.
	Client *http.Client

	// Logger logs requests that fail for any reason other than a miss.
	Logger *slog.Logger

	// Store is where the cache keeps its entries, each named for its SHA-256 hash: action results
	// under `bazel/actions/`, chunks of blobs under `bazel/chunks/`, the lists of a large blob's
	// chunks under `bazel/mappings/`, and what each download fetched under `bazel/assets/`. Chunks
	// are stored compressed, so none of it is what the HTTP cache keeps for `/bazel`.
	Store store.Store
}

// Serve answers gRPC requests on `listener` until `ctx` is done, then waits for the requests in
// flight to finish. A request whose handler panics fails, and is logged with its stack, rather than
// crashing the server, which gRPC doesn't prevent. Requests that succeed or miss are logged at the
// debug level.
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

	// Bazel fails a build that asks for compression from a cache that doesn't offer it, so blobs are
	// sent and taken as they are or compressed with zstd.
	compression := zstd.NewUnboundedPool(
		[]klauspost.EOption{klauspost.WithEncoderConcurrency(1)},
		[]klauspost.DOption{klauspost.WithDecoderConcurrency(1)},
	)

	provider := capabilities.NewMergingProvider([]capabilities.Provider{chunks, actions})
	chunking := capabilities.NewBaseCDCParametersFetcher(chunks)
	blobs := cas.NewReaderPutter(chunks, mappings)
	anyone := auth.NewStaticAuthorizer(func(digest.InstanceName) bool { return true })

	executionv2.RegisterCapabilitiesServer(server, capabilities.NewServer(provider))
	executionv2.RegisterActionCacheServer(server, grpcservers.NewActionCacheServer(actions))
	executionv2.RegisterContentAddressableStorageServer(
		server,
		grpcservers.NewContentAddressableStorageServer(
			chunks, mappings, chunking, blobs, anyone, anyone, maximumMessageSize, maximumChunkCount,
		),
	)
	bytestream.RegisterByteStreamServer(
		server,
		grpcservers.NewByteStreamServer(chunks, mappings, chunking, compression, blobs),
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
