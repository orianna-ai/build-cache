package cmd

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/store"
	"github.com/orianna-ai/build-cache/store/memory"
)

var serveMemoryCmd = &cobra.Command{
	Use:   "memory",
	Short: "Store the cache in memory, until the command stops",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return serve(cmd.Context(), func(context.Context) (store.Store, error) {
			return memory.NewStore(memory.Config{}), nil
		})
	},
}

func init() {
	serveCmd.AddCommand(serveMemoryCmd)
}
