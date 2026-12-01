package main

import (
	"context"
	"errors"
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

// options are the flags that every store's command shares.
type options struct {
	HTTPAddress string
	LLVMSocket  string
}

// newCommand constructs the `build-cache` command. A store is chosen by its subcommand, which takes
// that store's configuration as its flags.
func newCommand(home string) *cobra.Command {
	options := &options{}

	command := &cobra.Command{
		Use:          "build-cache",
		Short:        "Serve a remote build cache to Xcode, ccache, Gradle and Bazel",
		SilenceUsage: true,
	}

	flags := command.PersistentFlags()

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

	command.AddCommand(
		newMemoryCommand(options),
		newR2Command(options),
		newS3Command(options),
	)

	return command
}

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
