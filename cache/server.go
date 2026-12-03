package cache

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"

	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"github.com/orianna-ai/build-cache/cache/http"
	"github.com/orianna-ai/build-cache/cache/llvm"
	"github.com/orianna-ai/build-cache/store"
)

// Server serves a store to every build tool it has an address for, each in the protocol that tool
// speaks.
type Server struct {
	httpCache    *http.Cache
	httpListener net.Listener
	llvmCache    *llvm.Cache
	llvmListener net.Listener
	logger       *zap.Logger
}

// NewServer constructs a server for `store`, and listens on the HTTP address and LLVM socket in
// `config` so that an address in use or a bad socket path fails before anything is served. Once
// it's listening, it tells the process that detached it, if one did, that it's ready.
func NewServer(config Config, store store.Store) (*Server, error) {
	logger, err := zap.NewProduction()
	if err != nil {
		return nil, err
	}

	server := &Server{logger: logger}

	if config.HTTPAddress != "" {
		listener, err := net.Listen("tcp", config.HTTPAddress)
		if err != nil {
			return nil, err
		}

		server.httpListener = listener
		server.httpCache = &http.Cache{
			Logger: logger,
			Store:  store,
		}
	}

	if config.LLVMSocket != "" {
		if err := os.MkdirAll(filepath.Dir(config.LLVMSocket), 0o700); err != nil {
			server.close()
			return nil, err
		}

		if err := os.Remove(config.LLVMSocket); err != nil && !errors.Is(err, os.ErrNotExist) {
			server.close()
			return nil, err
		}

		listener, err := net.Listen("unix", config.LLVMSocket)
		if err != nil {
			server.close()
			return nil, err
		}

		server.llvmListener = listener
		server.llvmCache = &llvm.Cache{
			Logger: logger,
			Store:  store,
		}
	}

	notifyReady()

	return server, nil
}

// Serve serves the caches until `ctx` is done or one of them fails.
func (s *Server) Serve(ctx context.Context) error {
	group, ctx := errgroup.WithContext(ctx)

	if s.httpCache != nil {
		s.logger.Info("serving http cache", zap.Stringer("address", s.httpListener.Addr()))

		group.Go(func() error {
			return s.httpCache.Serve(ctx, s.httpListener)
		})
	}

	if s.llvmCache != nil {
		s.logger.Info("serving llvm cache", zap.Stringer("address", s.llvmListener.Addr()))

		group.Go(func() error {
			return s.llvmCache.Serve(ctx, s.llvmListener)
		})
	}

	return group.Wait()
}

// close closes the server's listeners, for a server that won't be served.
func (s *Server) close() {
	if s.httpListener != nil {
		s.httpListener.Close()
	}

	if s.llvmListener != nil {
		s.llvmListener.Close()
	}
}
