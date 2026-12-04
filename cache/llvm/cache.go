package llvm

import (
	"context"
	"log/slog"
	"math"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/logging"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/recovery"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"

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
	Logger *slog.Logger

	// Store is where the cache keeps its objects and values, under `llvm/cas/` and `llvm/kv/`.
	Store store.Store

	// TempDir is where objects are written when Xcode asks for them on disk rather than inline. Xcode
	// moves the files it's given, so it must be on the same volume as Xcode's own cache. It's created
	// if it doesn't exist. The default is `os.TempDir`.
	TempDir string
}

// Serve answers gRPC requests on `listener` until `ctx` is done, then waits for the requests in
// flight to finish. Xcode sends objects inline, so it lifts gRPC's 4 MiB limit on messages, which a
// large object would exceed. A request whose handler panics fails, and is logged with its stack,
// rather than crashing the server, which gRPC doesn't prevent. Requests that succeed are logged at
// the debug level. Objects left in `TempDir` by a client that never moved them are removed first.
func (c *Cache) Serve(ctx context.Context, listener net.Listener) error {
	c.removeAbandonedObjects()

	server := grpc.NewServer(
		grpc.MaxRecvMsgSize(math.MaxInt32),
		grpc.MaxSendMsgSize(math.MaxInt32),
		grpc.ChainUnaryInterceptor(
			logging.UnaryServerInterceptor(
				logging.LoggerFunc(func(ctx context.Context, level logging.Level, msg string, fields ...any) {
					c.Logger.Log(ctx, slog.Level(level), msg, fields...)
				}),
				logging.WithLevels(func(code codes.Code) logging.Level {
					if code == codes.OK {
						return logging.LevelDebug
					}

					return logging.DefaultServerCodeToLevel(code)
				}),
				logging.WithLogOnEvents(logging.FinishCall),
			),
			recovery.UnaryServerInterceptor(),
		),
	)

	casv1.RegisterCASDBServiceServer(server, &casService{Cache: c})
	keyvaluev1.RegisterKeyValueDBServer(server, &keyValueService{Cache: c})

	go func() {
		<-ctx.Done()
		server.GracefulStop()
	}()

	return server.Serve(listener)
}

// removeAbandonedObjects removes the objects in `TempDir` that are older than any request could
// still be using, which a client left behind by exiting before it moved them.
func (c *Cache) removeAbandonedObjects() {
	if c.TempDir == "" {
		return
	}

	paths, _ := filepath.Glob(filepath.Join(c.TempDir, "object-*"))

	for _, path := range paths {
		if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) > time.Hour {
			os.Remove(path)
		}
	}
}
