package cmd

import (
	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/store/memory"
)

var memoryCmd = &cobra.Command{
	Use:   "memory",
	Short: "Store the cache in memory, until the command stops",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return serve(cmd.Context(), memory.NewStore(memory.Config{}))
	},
}

func init() {
	rootCmd.AddCommand(memoryCmd)
}
