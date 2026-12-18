package cmd

import (
	"github.com/spf13/cobra"
)

var setupTurboCmd = &cobra.Command{
	Use:   "turbo",
	Short: "Point Turborepo's remote cache at the http cache",
	Long:  "Point Turborepo's remote cache at the http cache, by exporting TURBO_API, and TURBO_TEAM and TURBO_TOKEN, which Turborepo needs before it uses a remote cache but the http cache ignores.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		variables, err := setupTurbo(httpAddress)
		cobra.CheckErr(err)

		cobra.CheckErr(setupFormat.write(cmd.OutOrStdout(), variables))
	},
}

func init() {
	setupCmd.AddCommand(setupTurboCmd)
}

// setupTurbo returns the variables that point Turborepo at the HTTP cache.
func setupTurbo(httpAddress string) ([]variable, error) {
	return []variable{
		{Name: "TURBO_API", Value: "http://" + httpAddress + "/turbo"},
		{Name: "TURBO_TEAM", Value: "build-cache"},
		{Name: "TURBO_TOKEN", Value: "build-cache"},
	}, nil
}
