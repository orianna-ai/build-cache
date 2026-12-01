// Command build-cache is a remote build cache. It runs next to a build and serves a store to the
// build's tools in the protocol each one speaks: LLVM's compilation cache for Xcode over a Unix
// socket, and an HTTP cache for ccache, Gradle and Bazel.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"github.com/orianna-ai/build-cache/cache/http"
	"github.com/orianna-ai/build-cache/cache/llvm"
	"github.com/orianna-ai/build-cache/store"
	"github.com/orianna-ai/build-cache/store/memory"
	"github.com/orianna-ai/build-cache/store/r2"
	"github.com/orianna-ai/build-cache/store/s3"
)

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		panic(err)
	}

	bucket := flag.String(
		"bucket",
		"",
		"name of the r2 or s3 bucket to store the cache in",
	)

	httpAddress := flag.String(
		"http_address",
		"127.0.0.1:12321",
		"address to serve the http cache on, or empty to not serve it",
	)

	llvmSocket := flag.String(
		"llvm_socket",
		filepath.Join(home, ".build-cache", "llvm.sock"),
		"path of the unix socket to serve the llvm cache on, or empty to not serve it",
	)

	maxConnections := flag.Int(
		"max_connections",
		s3.DefaultMaxConnections,
		"maximum number of concurrent connections to the r2 or s3 bucket",
	)

	prefix := flag.String(
		"prefix",
		"",
		"prefix of every key in the bucket, so several caches can share it",
	)

	r2AccountId := flag.String(
		"r2_account_id",
		"a5fd65c096720c242cfdc94b9deabeb1", // orianna
		"cloudflare account id of the r2 bucket",
	)

	s3Endpoint := flag.String(
		"s3_endpoint",
		"",
		"url of a service that speaks s3's api to use instead of aws",
	)

	s3Region := flag.String(
		"s3_region",
		"",
		"region of the s3 bucket, or empty to use the environment's",
	)

	storeKind := flag.String(
		"store",
		"r2",
		"where to store the cache: memory, r2 or s3",
	)

	flag.Parse()

	logger, err := zap.NewProduction()
	if err != nil {
		panic(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *storeKind != "memory" && *bucket == "" {
		panic("-bucket is required")
	}

	var s store.Store

	switch *storeKind {
	case "memory":
		s = memory.NewStore(memory.Config{})

	case "r2":
		s, err = r2.NewStore(ctx, r2.Config{
			AccountId:      *r2AccountId,
			Bucket:         *bucket,
			MaxConnections: *maxConnections,
			Prefix:         *prefix,
		})

	case "s3":
		s, err = s3.NewStore(ctx, s3.Config{
			Bucket:         *bucket,
			Endpoint:       *s3Endpoint,
			MaxConnections: *maxConnections,
			Prefix:         *prefix,
			Region:         *s3Region,
		})

	default:
		err = fmt.Errorf("%q is not a store", *storeKind)
	}

	if err != nil {
		panic(err)
	}

	group, ctx := errgroup.WithContext(ctx)

	if *httpAddress != "" {
		listener, err := net.Listen("tcp", *httpAddress)
		if err != nil {
			panic(err)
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

	if *llvmSocket != "" {
		listener, err := listenUnix(*llvmSocket)
		if err != nil {
			panic(err)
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

	if err := group.Wait(); err != nil {
		panic(err)
	}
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
