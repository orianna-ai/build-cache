package cmd

import (
	"github.com/spf13/cobra"
)

var setupNxCmd = &cobra.Command{
	Use:   "nx",
	Short: "Point Nx's remote cache at the http cache",
	Long:  "Point Nx's remote cache at the http cache, by exporting NX_SELF_HOSTED_REMOTE_CACHE_SERVER. Nx only uses that cache in a workspace that isn't connected to Nx Cloud, so NX_NO_CLOUD is exported as true as well, unless it's already set. Nx fails a task when its remote cache can't be reached or answers with an error, so the cache has to be served, with its store reachable, while Nx runs.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		variables, err := setupNx(httpAddress)
		cobra.CheckErr(err)

		cobra.CheckErr(setupFormat.write(cmd.OutOrStdout(), variables))
	},
}

func init() {
	setupCmd.AddCommand(setupNxCmd)
}

// setupNx returns the variables that point Nx at the HTTP cache.
func setupNx(httpAddress string) ([]variable, error) {
	return []variable{
		{Name: "NX_SELF_HOSTED_REMOTE_CACHE_SERVER", Value: "http://" + httpAddress + "/nx"},
		{Name: "NX_NO_CLOUD", Value: "true"},
	}, nil
}
