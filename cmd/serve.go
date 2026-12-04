package cmd

import (
	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/cache"
)

var serverConfig = cache.Config{
	HTTPAddress: httpAddress,
	LLVMSocket:  llvmSocket,
	LLVMTempDir: llvmTempDir,
}

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Serve a store to build tools",
	Long:  "Serve a store to build tools, each in the protocol it speaks: an http cache on 127.0.0.1:12321, and an llvm cache on ~/.build-cache/llvm.sock. Choose a store with a subcommand, and configure it with that subcommand's flags.",
}

func init() {
	rootCmd.AddCommand(serveCmd)
}
