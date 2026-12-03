package llvm

import (
	"context"
	"math"
	"net"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	casv1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/cas/v1"
	keyvaluev1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/keyvalue/v1"
	"github.com/orianna-ai/build-cache/store"
)

// Cache is an LLVM compilation cache, which Xcode talks to over the socket in
// `COMPILATION_CACHE_REMOTE_SERVICE_PATH`. It's two gRPC services: a content-addressed store of
// objects (`CASDBService`), and a key-value store that maps the key of a compilation to the objects
// it produced (`KeyValueDB`).
type Cache struct {
	// Logger logs requests that fail for any reason other than a miss.
	Logger *zap.Logger

	// Store is where the cache keeps its objects and values, under `llvm/cas/` and `llvm/kv/`.
	Store store.Store

	// TempDir is where objects are written when Xcode asks for them on disk rather than inline. Xcode
	// moves the files it's given, so it must be on the same volume as Xcode's own cache. The default
	// is `os.TempDir`.
	TempDir string
}

// Serve answers gRPC requests on `listener` until `ctx` is done, then waits for the requests in
// flight to finish. Xcode sends objects inline, so it lifts gRPC's 4 MiB limit on messages, which a
// large object would exceed. A request whose handler panics fails with an `Internal` error, rather
// than crashing the server, which gRPC doesn't prevent.
func (c *Cache) Serve(ctx context.Context, listener net.Listener) error {
	server := grpc.NewServer(
		grpc.MaxRecvMsgSize(math.MaxInt32),
		grpc.MaxSendMsgSize(math.MaxInt32),
		grpc.UnaryInterceptor(c.recoverPanics),
	)

	casv1.RegisterCASDBServiceServer(server, &casService{Cache: c})
	keyvaluev1.RegisterKeyValueDBServer(server, &keyValueService{Cache: c})

	go func() {
		<-ctx.Done()
		server.GracefulStop()
	}()

	return server.Serve(listener)
}

func (c *Cache) recoverPanics(
	ctx context.Context,
	request any,
	info *grpc.UnaryServerInfo,
	handler grpc.UnaryHandler,
) (response any, err error) {
	defer func() {
		if r := recover(); r != nil {
			c.Logger.Error(
				"request panicked",
				zap.String("method", info.FullMethod),
				zap.Any("panic", r),
				zap.Stack("stack"),
			)

			err = status.Errorf(codes.Internal, "%s panicked: %v", info.FullMethod, r)
		}
	}()

	return handler(ctx, request)
}
