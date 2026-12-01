package cmd

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/cache"
)

var serverConfig cache.Config

// version is the version of the build, which a release sets with `-ldflags`.
var version = "dev"

var rootCmd = &cobra.Command{
	Use:          "build-cache",
	Short:        "Serve a remote build cache to Xcode, ccache, Gradle and Bazel",
	Long:         "Serve a remote build cache to Xcode, ccache, Gradle and Bazel. Choose a store with a subcommand, and configure it with that subcommand's flags.",
	SilenceUsage: true,
	Version:      version,
}

// Execute runs the command line until it finishes or the process is interrupted, and exits with a
// non-zero status if it fails.
func Execute() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := rootCmd.ExecuteContext(ctx)
	stop()

	if err != nil {
		os.Exit(1)
	}
}

func init() {
	home, err := os.UserHomeDir()
	cobra.CheckErr(err)

	rootCmd.PersistentFlags().StringVar(&serverConfig.HTTPAddress, "http-address", "127.0.0.1:12321", "address to serve the http cache on, or empty to not serve it")
	rootCmd.PersistentFlags().StringVar(&serverConfig.LLVMSocket, "llvm-socket", filepath.Join(home, ".build-cache", "llvm.sock"), "path of the unix socket to serve the llvm cache on, or empty to not serve it")
}
