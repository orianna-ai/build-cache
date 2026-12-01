package cmd

import (
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/cache"
)

var serverConfig cache.Config

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Serve a store to build tools",
	Long:  "Serve a store to build tools, each in the protocol it speaks. Choose a store with a subcommand, and configure it with that subcommand's flags.",
}

func init() {
	rootCmd.AddCommand(serveCmd)

	home, err := os.UserHomeDir()
	cobra.CheckErr(err)

	serveCmd.PersistentFlags().StringVar(&serverConfig.HTTPAddress, "http-address", "127.0.0.1:12321", "address to serve the http cache on, or empty to not serve it")
	serveCmd.PersistentFlags().StringVar(&serverConfig.LLVMSocket, "llvm-socket", filepath.Join(home, ".build-cache", "llvm.sock"), "path of the unix socket to serve the llvm cache on, or empty to not serve it")
}
