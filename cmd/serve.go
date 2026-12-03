package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/cache"
	"github.com/orianna-ai/build-cache/store"
)

var serverConfig = cache.Config{
	HTTPAddress: httpAddress,
	LLVMSocket:  llvmSocket,
}

var (
	serveDetach bool
	serveLog    string
)

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Serve a store to build tools",
	Long:  "Serve a store to build tools, each in the protocol it speaks: an http cache on 127.0.0.1:12321, and an llvm cache on ~/.build-cache/llvm.sock. Choose a store with a subcommand, and configure it with that subcommand's flags. With --detach, it serves in the background and returns once it's listening.",
}

func init() {
	rootCmd.AddCommand(serveCmd)

	serveCmd.PersistentFlags().BoolVar(&serveDetach, "detach", false, "serve in the background, and return once it's listening")
	serveCmd.PersistentFlags().StringVar(&serveLog, "log", defaultServeLog, "file a detached server logs to")
}

var defaultServeLog = func() string {
	home, err := os.UserHomeDir()
	cobra.CheckErr(err)

	return filepath.Join(home, ".build-cache", "serve.log")
}()

// serve serves the store `newStore` opens, in the background if --detach asks for it.
func serve(ctx context.Context, newStore func(context.Context) (store.Store, error)) error {
	if serveDetach {
		return cache.Detach(ctx, withoutDetach(os.Args[1:]), serveLog)
	}

	store, err := newStore(ctx)
	if err != nil {
		return err
	}

	server, err := cache.NewServer(serverConfig, store)
	if err != nil {
		return err
	}

	return server.Serve(ctx)
}

// withoutDetach gets `args` without --detach, however it's spelled.
func withoutDetach(args []string) []string {
	var without []string

	for _, arg := range args {
		if name, _, _ := strings.Cut(arg, "="); name != "--detach" {
			without = append(without, arg)
		}
	}

	return without
}
