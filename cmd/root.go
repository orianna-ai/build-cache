package cmd

import (
	"path/filepath"

	"github.com/spf13/cobra"
)

// options are the flags that every store's command shares.
type options struct {
	HTTPAddress string
	LLVMSocket  string
}

// NewCommand constructs the `build-cache` command. A store is chosen by its subcommand, which takes
// that store's configuration as its flags.
func NewCommand(home string) *cobra.Command {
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
		newS3Command(options),
	)

	return command
}
