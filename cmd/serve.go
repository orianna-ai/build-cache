package cmd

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

// serve serves `s` to every build tool in `options` until `ctx` is done.
func serve(ctx context.Context, options *options, s store.Store) error {
	logger, err := zap.NewProduction()
	if err != nil {
		return err
	}

	group, ctx := errgroup.WithContext(ctx)

	if options.HTTPAddress != "" {
		listener, err := net.Listen("tcp", options.HTTPAddress)
		if err != nil {
			return err
		}

		cache := &http.Cache{
			Logger: logger,
			Store:  s,
		}

		logger.Info("serving http cache", zap.Stringer("address", listener.Addr()))

		group.Go(func() error {
			return cache.Serve(ctx, listener)
		})
	}

	if options.LLVMSocket != "" {
		listener, err := listenUnix(options.LLVMSocket)
		if err != nil {
			return err
		}

		cache := &llvm.Cache{
			Logger: logger,
			Store:  s,
		}

		logger.Info("serving llvm cache", zap.Stringer("address", listener.Addr()))

		group.Go(func() error {
			return cache.Serve(ctx, listener)
		})
	}

	return group.Wait()
}

// listenUnix listens on a Unix socket at `path`. A socket left behind by a previous run would stop
// it from listening, so it's removed first.
func listenUnix(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}

	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	return net.Listen("unix", path)
}
