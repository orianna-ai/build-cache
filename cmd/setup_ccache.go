package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var setupCcacheCmd = &cobra.Command{
	Use:   "ccache",
	Short: "Print the url ccache's remote storage should point at",
	Long:  "Print the url ccache's remote storage should point at, the http cache. ccache reads it from CCACHE_REMOTE_STORAGE, or from remote_storage in its configuration.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Fprintln(cmd.OutOrStdout(), setupCcache(httpAddress))
	},
}

func init() {
	setupCmd.AddCommand(setupCcacheCmd)
}

func setupCcache(httpAddress string) string {
	return fmt.Sprintf("http://%s/ccache", httpAddress)
}
