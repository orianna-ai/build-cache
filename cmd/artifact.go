package cmd

import "github.com/spf13/cobra"

var artifactCmd = &cobra.Command{
	Use:   "artifact",
	Short: "Save and restore outputs under a key",
	Long:  "Save outputs under a key and restore them, falling back to the outputs saved most recently under a prefix. A cache that can't be reached never fails the build.",
}

func init() {
	rootCmd.AddCommand(artifactCmd)
}
