package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var setupNxCmd = &cobra.Command{
	Use:   "nx",
	Short: "Point Nx's remote cache at the http cache",
	Long:  "Point Nx's remote cache at the http cache, by exporting NX_SELF_HOSTED_REMOTE_CACHE_SERVER. Nx fails a task when its remote cache can't be reached or answers with an error, so the cache has to be served, with its store reachable, while Nx runs.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupNx(httpAddress)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupNxCmd)
}

func setupNx(httpAddress string) (string, error) {
	return fmt.Sprintf(`
[ -n "${NX_SELF_HOSTED_REMOTE_CACHE_SERVER:-}" ] || export NX_SELF_HOSTED_REMOTE_CACHE_SERVER='http://%s/nx'
`[1:], httpAddress), nil
}
