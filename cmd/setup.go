package cmd

import (
	"github.com/spf13/cobra"
)

var setupHTTPAddress string

var setupCmd = &cobra.Command{
	Use:   "setup",
	Short: "Point build tools at the cache",
	Long:  "Point build tools at the cache, for every build the current user runs. Choose a build tool with a subcommand.",
}

func init() {
	rootCmd.AddCommand(setupCmd)

	setupCmd.PersistentFlags().StringVar(&setupHTTPAddress, "http-address", "127.0.0.1:12321", "address the http cache is served on")
}
