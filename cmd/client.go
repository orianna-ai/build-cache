package cmd

import "github.com/spf13/cobra"

var clientCmd = &cobra.Command{
	Use:    "client",
	Short:  "Connect a build tool to the cache",
	Long:   "Connect a build tool to the cache that serve is serving. Build tools run these themselves, as setup configures them to, so they're hidden from help.",
	Hidden: true,
}

func init() {
	rootCmd.AddCommand(clientCmd)
}
