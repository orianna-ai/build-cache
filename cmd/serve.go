package cmd

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/cache"
	"github.com/orianna-ai/build-cache/store"
)

var serverConfig = cache.Config{
	HTTPAddress: httpAddress,
	LLVMSocket:  llvmSocket,
}

var (
	serveDetach    bool
	serveLog       string
	serveSupervise bool
)

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Serve a store to build tools",
	Long:  "Serve a store to build tools, each in the protocol it speaks: an http cache on 127.0.0.1:12321, and an llvm cache on ~/.build-cache/llvm.sock. Choose a store with a subcommand, and configure it with that subcommand's flags. With --detach, it serves in the background, restarts whenever it stops, and returns once build tools can reach it.",
}

func init() {
	rootCmd.AddCommand(serveCmd)

	serveCmd.PersistentFlags().BoolVar(&serveDetach, "detach", false, "serve in the background, restart whenever it stops, and return once build tools can reach it")
	serveCmd.PersistentFlags().StringVar(&serveLog, "log", defaultServeLog, "file a detached server logs to")
	serveCmd.PersistentFlags().BoolVar(&serveSupervise, "supervise", false, "run the server, and run it again whenever it stops")

	cobra.CheckErr(serveCmd.PersistentFlags().MarkHidden("supervise"))
}

// serve serves the store newStore opens, detached or supervised if the flags ask for it.
func serve(ctx context.Context, newStore func(context.Context) (store.Store, error)) error {
	switch {
	case serveDetach:
		return detach(ctx, serveLog)
	case serveSupervise:
		return supervise(ctx)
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
