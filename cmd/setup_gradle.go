package cmd

import (
	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/setup"
)

var setupGradleCmd = &cobra.Command{
	Use:   "gradle",
	Short: "Point Gradle's remote build cache at the http cache",
	Long:  "Point Gradle's remote build cache at the http cache, with an init script in the init.d directory of Gradle's user home.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		path, err := setup.Gradle(setupHTTPAddress)
		cobra.CheckErr(err)

		cmd.Printf("wrote %s\n", path)
	},
}

func init() {
	setupCmd.AddCommand(setupGradleCmd)
}
