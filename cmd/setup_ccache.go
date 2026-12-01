package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var setupCcacheCmd = &cobra.Command{
	Use:   "ccache",
	Short: "Point ccache's remote storage at the http cache",
	Long:  "Point ccache's remote storage at the http cache, by exporting CCACHE_REMOTE_STORAGE, which overrides remote_storage in ccache's configuration.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupCcache(httpAddress)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupCcacheCmd)
}

func setupCcache(httpAddress string) (string, error) {
	return exportVariable("CCACHE_REMOTE_STORAGE", fmt.Sprintf("http://%s/ccache", httpAddress)), nil
}
