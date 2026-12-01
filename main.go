// Command build-cache is a remote build cache backed by an S3-compatible bucket. It runs next to a
// build and serves the bucket to the build's tools in the protocol each one speaks: Xcode's
// compilation cache over a Unix socket, and an HTTP cache for ccache, Gradle and Bazel.
//
// Credentials come from the standard AWS environment, such as `AWS_ACCESS_KEY_ID` and
// `AWS_SECRET_ACCESS_KEY`.
package main

import (
	"context"
	"errors"
	"flag"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"

	casv1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/cas/v1"
	keyvaluev1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/keyvalue/v1"
	"github.com/orianna-ai/build-cache/httpcache"
	"github.com/orianna-ai/build-cache/storage"
	"github.com/orianna-ai/build-cache/xcode"
)

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		panic(err)
	}

	bucket := flag.String(
		"bucket",
		"",
		"name of the bucket to store the cache in",
	)

	endpoint := flag.String(
		"endpoint",
		"",
		"url of an S3-compatible service to use instead of AWS, such as Cloudflare R2",
	)

	httpAddress := flag.String(
		"http_address",
		"127.0.0.1:12321",
		"address to serve the HTTP cache on, or empty to not serve it",
	)

	maxConnections := flag.Int(
		"max_connections",
		256,
		"maximum number of concurrent connections to the storage service",
	)

	prefix := flag.String(
		"prefix",
		"",
		"prefix of every key in the bucket, so several caches can share it",
	)

	region := flag.String(
		"region",
		"auto",
		"region of the bucket",
	)

	xcodeSocket := flag.String(
		"xcode_socket",
		filepath.Join(home, ".build-cache", "xcode.sock"),
		"path to serve the Xcode compilation cache on, or empty to not serve it",
	)

	flag.Parse()

	if *bucket == "" {
		panic("-bucket is required")
	}

	logger, err := zap.NewProduction()
	if err != nil {
		panic(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client, err := storage.NewS3Client(ctx, *endpoint, *region, *maxConnections)
	if err != nil {
		panic(err)
	}

	store := &storage.S3{
		Bucket: *bucket,
		Client: client,
		Prefix: *prefix,
	}

	group, ctx := errgroup.WithContext(ctx)

	if *httpAddress != "" {
		group.Go(func() error {
			return serveHTTP(ctx, logger, store, *httpAddress)
		})
	}

	if *xcodeSocket != "" {
		group.Go(func() error {
			return serveXcode(ctx, logger, store, *xcodeSocket)
		})
	}

	if err := group.Wait(); err != nil {
		panic(err)
	}
}

// serveHTTP serves the HTTP cache on `address` until `ctx` is done.
func serveHTTP(
	ctx context.Context,
	logger *zap.Logger,
	store storage.Storage,
	address string,
) error {
	server := &http.Server{
		Addr: address,
		Handler: &httpcache.Handler{
			Logger:  logger,
			Storage: store,
		},
	}

	go func() {
		<-ctx.Done()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		server.Shutdown(shutdownCtx)
	}()

	logger.Info("serving http cache", zap.String("address", address))

	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}

// serveXcode serves the Xcode compilation cache on a Unix socket at `path` until `ctx` is done. A
// socket left behind by a previous run would stop it from listening, so it's removed first.
func serveXcode(
	ctx context.Context,
	logger *zap.Logger,
	store storage.Storage,
	path string,
) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}

	// Xcode sends small objects inline, and gRPC's default 4 MiB limit would reject a large one.
	server := grpc.NewServer(
		grpc.MaxRecvMsgSize(math.MaxInt32),
		grpc.MaxSendMsgSize(math.MaxInt32),
	)

	casv1.RegisterCASDBServiceServer(server, &xcode.CAS{
		Logger:  logger,
		Storage: store,
	})

	keyvaluev1.RegisterKeyValueDBServer(server, &xcode.KeyValue{
		Logger:  logger,
		Storage: store,
	})

	go func() {
		<-ctx.Done()
		server.GracefulStop()
	}()

	logger.Info("serving xcode cache", zap.String("path", path))

	return server.Serve(listener)
}
