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
	// HTTPAddress is the TCP address to serve the HTTP cache on, for ccache, Gradle and Bazel. If
	// it's empty, the HTTP cache isn't served.
	HTTPAddress string

	// LLVMSocket is the path of the Unix socket to serve the LLVM cache on, for Xcode. A socket left
	// behind at the path by a previous run is replaced. If it's empty, the LLVM cache isn't served.
	LLVMSocket string

	// Logger logs which caches are served, and requests that fail for any reason other than a miss.
	Logger *zap.Logger

	// Store is where every cache keeps its entries.
	Store store.Store
}

// Serve serves the caches until `ctx` is done or one of them fails.
func (s *Server) Serve(ctx context.Context) error {
	group, ctx := errgroup.WithContext(ctx)

	if s.HTTPAddress != "" {
		listener, err := net.Listen("tcp", s.HTTPAddress)
		if err != nil {
			return err
		}

		httpCache := &http.Cache{
			Logger: s.Logger,
			Store:  s.Store,
		}

		s.Logger.Info("serving http cache", zap.Stringer("address", listener.Addr()))

		group.Go(func() error {
			return httpCache.Serve(ctx, listener)
		})
	}

	if s.LLVMSocket != "" {
		if err := os.MkdirAll(filepath.Dir(s.LLVMSocket), 0o700); err != nil {
			return err
		}

		if err := os.Remove(s.LLVMSocket); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}

		listener, err := net.Listen("unix", s.LLVMSocket)
		if err != nil {
			return err
		}

		llvmCache := &llvm.Cache{
			Logger: s.Logger,
			Store:  s.Store,
		}

		s.Logger.Info("serving llvm cache", zap.Stringer("address", listener.Addr()))

		group.Go(func() error {
			return llvmCache.Serve(ctx, listener)
		})
	}

	return group.Wait()
}
