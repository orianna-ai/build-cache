package cmd

import (
	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/setup"
)

var setupCcacheCmd = &cobra.Command{
	Use:   "ccache",
	Short: "Point ccache's remote storage at the http cache",
	Long:  "Point ccache's remote storage at the http cache, by setting remote_storage in ccache's configuration with ccache --set-config.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		err := setup.Ccache(cmd.Context(), setupHTTPAddress)
		cobra.CheckErr(err)

		cmd.Println("set ccache's remote_storage")
	},
}

func init() {
	setupCmd.AddCommand(setupCcacheCmd)
}
