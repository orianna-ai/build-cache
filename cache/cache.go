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

// Cache serves a store to every build tool it has an address for, each in the protocol that tool
// speaks.
type Cache struct {
	httpCache    *http.Cache
	httpListener net.Listener
	llvmCache    *llvm.Cache
	llvmListener net.Listener
	logger       *zap.Logger
}

// NewCache constructs a cache for `store`, and listens on the HTTP address and LLVM socket in
// `config` so that an address in use or a bad socket path fails before anything is served.
func NewCache(config Config, store store.Store) (*Cache, error) {
	logger, err := zap.NewProduction()
	if err != nil {
		return nil, err
	}

	cache := &Cache{logger: logger}

	if config.HTTPAddress != "" {
		listener, err := net.Listen("tcp", config.HTTPAddress)
		if err != nil {
			return nil, err
		}

		cache.httpListener = listener
		cache.httpCache = &http.Cache{
			Logger: logger,
			Store:  store,
		}
	}

	if config.LLVMSocket != "" {
		if err := os.MkdirAll(filepath.Dir(config.LLVMSocket), 0o700); err != nil {
			cache.close()
			return nil, err
		}

		if err := os.Remove(config.LLVMSocket); err != nil && !errors.Is(err, os.ErrNotExist) {
			cache.close()
			return nil, err
		}

		listener, err := net.Listen("unix", config.LLVMSocket)
		if err != nil {
			cache.close()
			return nil, err
		}

		cache.llvmListener = listener
		cache.llvmCache = &llvm.Cache{
			Logger: logger,
			Store:  store,
		}
	}

	return cache, nil
}

// Serve serves the caches until `ctx` is done or one of them fails.
func (c *Cache) Serve(ctx context.Context) error {
	group, ctx := errgroup.WithContext(ctx)

	if c.httpCache != nil {
		c.logger.Info("serving http cache", zap.Stringer("address", c.httpListener.Addr()))

		group.Go(func() error {
			return c.httpCache.Serve(ctx, c.httpListener)
		})
	}

	if c.llvmCache != nil {
		c.logger.Info("serving llvm cache", zap.Stringer("address", c.llvmListener.Addr()))

		group.Go(func() error {
			return c.llvmCache.Serve(ctx, c.llvmListener)
		})
	}

	return group.Wait()
}

// close closes the cache's listeners, for a cache that won't be served.
func (c *Cache) close() {
	if c.httpListener != nil {
		c.httpListener.Close()
	}

	if c.llvmListener != nil {
		c.llvmListener.Close()
	}
}
