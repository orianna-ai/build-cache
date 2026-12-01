package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := newCommand(home).ExecuteContext(ctx); err != nil {
		os.Exit(1)
	}
}

// options are the command's flags.
type options struct {
	Bucket         string
	HTTPAddress    string
	LLVMSocket     string
	MaxConnections int
	Prefix         string
	R2AccountId    string
	S3Endpoint     string
	S3Region       string
	Store          string
}

// newCommand constructs the `build-cache` command, which serves a store to every build tool it's
// configured for until it's interrupted.
func newCommand(home string) *cobra.Command {
	options := &options{}

	command := &cobra.Command{
		Use:   "build-cache",
		Short: "Serve a remote build cache to Xcode, ccache, Gradle and Bazel",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, args []string) error {
			return run(command.Context(), options)
		},
		SilenceUsage: true,
	}

	flags := command.Flags()

	flags.StringVar(
		&options.Bucket,
		"bucket",
		"",
		"name of the r2 or s3 bucket to store the cache in",
	)

	flags.StringVar(
		&options.HTTPAddress,
		"http-address",
		"127.0.0.1:12321",
		"address to serve the http cache on, or empty to not serve it",
	)

	flags.StringVar(
		&options.LLVMSocket,
		"llvm-socket",
		filepath.Join(home, ".build-cache", "llvm.sock"),
		"path of the unix socket to serve the llvm cache on, or empty to not serve it",
	)

	flags.IntVar(
		&options.MaxConnections,
		"max-connections",
		256,
		"maximum number of concurrent connections to the r2 or s3 bucket",
	)

	flags.StringVar(
		&options.Prefix,
		"prefix",
		"",
		"prefix of every key in the bucket, so several caches can share it",
	)

	flags.StringVar(
		&options.R2AccountId,
		"r2-account-id",
		"a5fd65c096720c242cfdc94b9deabeb1", // orianna
		"cloudflare account id of the r2 bucket",
	)

	flags.StringVar(
		&options.S3Endpoint,
		"s3-endpoint",
		"",
		"url of a service that speaks s3's api to use instead of aws",
	)

	flags.StringVar(
		&options.S3Region,
		"s3-region",
		"",
		"region of the s3 bucket, or empty to use the environment's",
	)

	flags.StringVar(
		&options.Store,
		"store",
		"r2",
		"where to store the cache: memory, r2 or s3",
	)

	return command
}

// run serves a store to every build tool in `options` until `ctx` is done.
func run(ctx context.Context, options *options) error {
	if options.Store != "memory" && options.Bucket == "" {
		return errors.New("--bucket is required")
	}

	logger, err := zap.NewProduction()
	if err != nil {
		return err
	}

	var s store.Store

	switch options.Store {
	case "memory":
		s = memory.NewStore(memory.Config{})

	case "r2":
		s, err = r2.NewStore(ctx, r2.Config{
			AccountId:      options.R2AccountId,
			Bucket:         options.Bucket,
			MaxConnections: options.MaxConnections,
			Prefix:         options.Prefix,
		})

	case "s3":
		s, err = s3.NewStore(ctx, s3.Config{
			Bucket:         options.Bucket,
			Endpoint:       options.S3Endpoint,
			MaxConnections: options.MaxConnections,
			Prefix:         options.Prefix,
			Region:         options.S3Region,
		})

	default:
		err = fmt.Errorf("%q is not a store", options.Store)
	}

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
