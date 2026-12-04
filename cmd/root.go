package cmd

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"
)

const httpAddress = "127.0.0.1:12321"

var llvmSocket = func() string {
	home, err := os.UserHomeDir()
	cobra.CheckErr(err)

	return filepath.Join(home, ".build-cache", "llvm.sock")
}()

// llvmTempDir is next to Xcode's own cache, which is in DerivedData unless a project moves it, so
// the files Xcode is given can be moved into its cache without crossing volumes.
var llvmTempDir = func() string {
	home, err := os.UserHomeDir()
	cobra.CheckErr(err)

	return filepath.Join(home, "Library", "Developer", "Xcode", "DerivedData", "build-cache.noindex")
}()

var version = "dev"

var rootCmd = &cobra.Command{
	Use:          "build-cache",
	Short:        "A remote build cache for Xcode, ccache, Gradle and Bazel",
	Long:         "A remote build cache for Xcode, ccache, Gradle and Bazel. Serve a store to build tools with serve, and point build tools at it with setup.",
	SilenceUsage: true,
	Version:      version,
}

// Execute runs the command line until it finishes or the process is interrupted, and exits with a
// non-zero status if it fails: the status of a process the command ran, if that's why it failed,
// and otherwise 1.
func Execute() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := rootCmd.ExecuteContext(ctx)
	stop()

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		os.Exit(exitErr.ExitCode())
	} else if err != nil {
		os.Exit(1)
	}
}
