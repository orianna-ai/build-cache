package cmd

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"
)

// httpAddress and llvmSocket are fixed rather than flags, so that setup always points build tools
// where serve serves.
const httpAddress = "127.0.0.1:12321"

var llvmSocket = func() string {
	home, err := os.UserHomeDir()
	cobra.CheckErr(err)

	return filepath.Join(home, ".build-cache", "llvm.sock")
}()

// version is the version of the build, which a release sets with `-ldflags`.
var version = "dev"

var rootCmd = &cobra.Command{
	Use:          "build-cache",
	Short:        "A remote build cache for Xcode, ccache, Gradle and Bazel",
	Long:         "A remote build cache for Xcode, ccache, Gradle and Bazel. Serve a store to build tools with serve, and point build tools at it with setup.",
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
