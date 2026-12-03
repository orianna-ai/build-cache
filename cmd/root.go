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

var version = "dev"

var rootCmd = &cobra.Command{
	Use:           "build-cache",
	Short:         "A remote build cache for Xcode, ccache, Gradle and Bazel",
	Long:          "A remote build cache for Xcode, ccache, Gradle and Bazel. Serve a store to build tools with serve, and point build tools at it with setup.",
	SilenceErrors: true,
	SilenceUsage:  true,
	Version:       version,
}

// Execute runs the command line until it finishes or the process is interrupted, and exits with a
// non-zero status if it fails: a command `run` ran exits with its own status, and any other failure
// is printed and exits with 1.
func Execute() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := rootCmd.ExecuteContext(ctx)
	stop()

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		os.Exit(exitErr.ExitCode())
	} else if err != nil {
		rootCmd.PrintErrln("Error:", err)
		os.Exit(1)
	}
}
