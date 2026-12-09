package cmd

import (
	"fmt"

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

// setupTurbo returns the shell code that points Turborepo at the HTTP cache.
func setupTurbo(httpAddress string) (string, error) {
	return fmt.Sprintf(`
[ -n "${TURBO_API:-}" ] || export TURBO_API='http://%s/turbo'
[ -n "${TURBO_TEAM:-}" ] || export TURBO_TEAM='build-cache'
[ -n "${TURBO_TOKEN:-}" ] || export TURBO_TOKEN='build-cache'
`, httpAddress), nil
}
