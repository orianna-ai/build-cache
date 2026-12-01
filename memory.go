package main

import (
	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/store/memory"
)

// newMemoryCommand constructs the `memory` command, which serves a store that keeps its entries in
// memory.
func newMemoryCommand(options *options) *cobra.Command {
	return &cobra.Command{
		Use:   "memory",
		Short: "Store the cache in memory, until the command stops",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, args []string) error {
			return serve(command.Context(), options, memory.NewStore(memory.Config{}))
		},
	}
}
