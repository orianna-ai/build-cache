package bazel

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"path"

	"github.com/buildbarn/bb-remote-asset/pkg/fetch"
	"github.com/buildbarn/bb-storage/pkg/blobstore"
	"github.com/buildbarn/bb-storage/pkg/blobstore/grpcservers"
	"github.com/buildbarn/bb-storage/pkg/capabilities"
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

// readChunkSize is how much of a blob the cache sends Bazel in one message.
const readChunkSize = 64 * 1024

// Cache is a Bazel remote cache and remote downloader, which Bazel talks to over gRPC. It's the
// part of the Remote Execution API a cache needs (`Capabilities`, `ActionCache`,
// `ContentAddressableStorage` and `ByteStream`) and the Remote Asset API's `Fetch`, which Bazel
// downloads the files of external repositories through. A download whose checksum Bazel knows is
// answered from the store without a request to where the file is published, so the files Bazel
// would keep in its repository cache are shared the way action outputs are.
//
// Bazel only uses a remote downloader with a gRPC cache, and reads what it fetched from that cache,
// which is why the HTTP cache can't serve downloads.
//
// The services themselves are Buildbarn's, from `bb-storage` and `bb-remote-asset`, reading and
// writing the store through `blobAccess`.
type Cache struct {
	// Client downloads the files Bazel asks for that aren't in the store. The default is
	// `http.DefaultClient`.
	Client *http.Client

	// Logger logs requests that fail for any reason other than a miss.
	Logger *slog.Logger

	// Store is where the cache keeps its entries: action results under `http/bazel/ac/` and blobs
	// under `http/bazel/cas/`, each named for its SHA-256 hash, which is where the HTTP cache keeps
	// what Bazel sends to `/bazel`, so a Bazel that uses either one reads what the other wrote.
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

	blobs := blobstore.NewEmptyBlobInjectingBlobAccess(&blobAccess{
		store:   c.Store,
		logger:  c.Logger,
		key:     blobKey,
		buffers: blobstore.CASReadBufferFactory,
		capabilities: &executionv2.CacheCapabilities{
			DigestFunctions:             []executionv2.DigestFunction_Value{executionv2.DigestFunction_SHA256},
			SymlinkAbsolutePathStrategy: executionv2.SymlinkAbsolutePathStrategy_ALLOWED,
			SupportedCompressors:        []executionv2.Compressor_Value{executionv2.Compressor_ZSTD},
		},
	})

	actions := &blobAccess{
		store:   c.Store,
		logger:  c.Logger,
		key:     actionKey,
		buffers: blobstore.ACReadBufferFactory,
		capabilities: &executionv2.CacheCapabilities{
			ActionCacheUpdateCapabilities: &executionv2.ActionCacheUpdateCapabilities{UpdateEnabled: true},
		},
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

	executionv2.RegisterCapabilitiesServer(
		server,
		capabilities.NewServer(capabilities.NewMergingProvider([]capabilities.Provider{blobs, actions})),
	)
	executionv2.RegisterActionCacheServer(server, grpcservers.NewActionCacheServer(actions, maximumMessageSize))
	executionv2.RegisterContentAddressableStorageServer(
		server,
		grpcservers.NewContentAddressableStorageServer(blobs, maximumMessageSize),
	)
	bytestream.RegisterByteStreamServer(server, grpcservers.NewByteStreamServer(blobs, readChunkSize, compression))
	assetv1.RegisterFetchServer(server, &fetchService{Cache: c, fetcher: fetch.NewHTTPFetcher(client, blobs)})

	go func() {
		<-ctx.Done()
		server.GracefulStop()
	}()

	return server.Serve(listener)
}

// actionKey is where the store keeps the result of the action with `hash`.
func actionKey(hash string) string {
	return path.Join("http", "bazel", "ac", hash)
}

// blobKey is where the store keeps the blob with `hash`.
func blobKey(hash string) string {
	return path.Join("http", "bazel", "cas", hash)
}
