package cache

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"

	"golang.org/x/sync/errgroup"

	"github.com/orianna-ai/build-cache/cache/bazel"
	"github.com/orianna-ai/build-cache/cache/http"
	"github.com/orianna-ai/build-cache/cache/llvm"
	"github.com/orianna-ai/build-cache/store"
)

// Server serves a store to every build tool it has an address for, each in the protocol that tool
// speaks.
type Server struct {
	bazelCache    *bazel.Cache
	bazelListener net.Listener
	httpCache     *http.Cache
	httpListener  net.Listener
	llvmCache     *llvm.Cache
	llvmListener  net.Listener
	logger        *slog.Logger
}

// NewServer constructs a server for `store`, and listens on the Bazel address, HTTP address and
// LLVM socket in `config` so that an address in use or a bad socket path fails before anything is
// served.
func NewServer(config Config, store store.Store) (*Server, error) {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	server := &Server{logger: logger}

	if config.BazelAddress != "" {
		listener, err := net.Listen("tcp", config.BazelAddress)
		if err != nil {
			return nil, err
		}

		server.bazelListener = listener
		server.bazelCache = &bazel.Cache{
			Logger: logger,
			Store:  store,
		}
	}

	if config.HTTPAddress != "" {
		listener, err := net.Listen("tcp", config.HTTPAddress)
		if err != nil {
			server.close()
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
			Logger:  logger,
			Store:   store,
			TempDir: config.LLVMTempDir,
		}
	}

	return server, nil
}

// Serve serves the caches until `ctx` is done or one of them fails.
func (s *Server) Serve(ctx context.Context) error {
	group, ctx := errgroup.WithContext(ctx)

	if s.bazelCache != nil {
		s.logger.Info("serving bazel cache", slog.String("address", s.bazelListener.Addr().String()))

		group.Go(func() error {
			return s.bazelCache.Serve(ctx, s.bazelListener)
		})
	}

	if s.httpCache != nil {
		s.logger.Info("serving http cache", slog.String("address", s.httpListener.Addr().String()))

		group.Go(func() error {
			return s.httpCache.Serve(ctx, s.httpListener)
		})
	}

	if s.llvmCache != nil {
		s.logger.Info("serving llvm cache", slog.String("address", s.llvmListener.Addr().String()))

		group.Go(func() error {
			return s.llvmCache.Serve(ctx, s.llvmListener)
		})
	}

	return group.Wait()
}

// close closes the server's listeners, for a server that won't be served.
func (s *Server) close() {
	if s.bazelListener != nil {
		s.bazelListener.Close()
	}

	if s.httpListener != nil {
		s.httpListener.Close()
	}

	if s.llvmListener != nil {
		s.llvmListener.Close()
	}
}
