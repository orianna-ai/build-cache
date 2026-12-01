package cmd

import (
	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/cache"
	"github.com/orianna-ai/build-cache/store/memory"
)

var memoryCmd = &cobra.Command{
	Use:   "memory",
	Short: "Store the cache in memory, until the command stops",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		server, err := cache.NewServer(serverConfig, memory.NewStore(memory.Config{}))
		cobra.CheckErr(err)

		cobra.CheckErr(server.Serve(cmd.Context()))
	},
}

func init() {
	rootCmd.AddCommand(memoryCmd)
}
