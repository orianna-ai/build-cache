package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var setupTurboCmd = &cobra.Command{
	Use:   "turbo",
	Short: "Point Turborepo's remote cache at the http cache",
	Long:  "Point Turborepo's remote cache at the http cache, by exporting TURBO_API, and TURBO_TEAM and TURBO_TOKEN, which Turborepo needs before it uses a remote cache but the http cache ignores.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupTurbo(httpAddress)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupTurboCmd)
}

func setupTurbo(httpAddress string) (string, error) {
	var script strings.Builder

	script.WriteString(exportVariable("TURBO_API", fmt.Sprintf("http://%s/turbo", httpAddress)))
	script.WriteString(exportVariable("TURBO_TEAM", "build-cache"))
	script.WriteString(exportVariable("TURBO_TOKEN", "build-cache"))

	return script.String(), nil
}
