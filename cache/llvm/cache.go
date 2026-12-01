// Package llvm serves LLVM's remote caching protocol, which is what Xcode's
// `COMPILATION_CACHE_ENABLE_PLUGIN` talks to over the gRPC socket in
// `COMPILATION_CACHE_REMOTE_SERVICE_PATH`.
package llvm

import (
	"context"
	"math"
	"net"

	"go.uber.org/zap"
	"google.golang.org/grpc"

	casv1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/cas/v1"
	keyvaluev1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/keyvalue/v1"
	"github.com/orianna-ai/build-cache/store"
)

// Cache is an LLVM compilation cache. It's two gRPC services: a content-addressed store of objects
// (`CASDBService`), and a key-value store that maps the key of a compilation to the objects it
// produced (`KeyValueDB`).
type Cache struct {
	Logger *zap.Logger
	Store  store.Store

	// TempDir is where objects are written when Xcode asks for them on disk rather than inline. Xcode
	// moves the files it's given, so it must be on the same volume as Xcode's own cache. The default
	// is `os.TempDir`.
	TempDir string
}

// Serve answers gRPC requests on `listener` until `ctx` is done, then waits for the requests in
// flight to finish.
func (c *Cache) Serve(ctx context.Context, listener net.Listener) error {
	// Xcode sends small objects inline, and gRPC's default 4 MiB limit would reject a large one.
	server := grpc.NewServer(
		grpc.MaxRecvMsgSize(math.MaxInt32),
		grpc.MaxSendMsgSize(math.MaxInt32),
	)

	casv1.RegisterCASDBServiceServer(server, &casService{Cache: c})
	keyvaluev1.RegisterKeyValueDBServer(server, &keyValueService{Cache: c})

	go func() {
		<-ctx.Done()
		server.GracefulStop()
	}()

	return server.Serve(listener)
}
