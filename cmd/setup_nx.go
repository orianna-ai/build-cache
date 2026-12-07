package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var setupNxCmd = &cobra.Command{
	Use:   "nx",
	Short: "Point Nx's remote cache at the http cache",
	Long:  "Point Nx's remote cache at the http cache, by exporting NX_SELF_HOSTED_REMOTE_CACHE_SERVER. Nx only uses that cache in a workspace that isn't connected to Nx Cloud, so NX_NO_CLOUD is exported as true as well, unless it's already set. Nx fails a task when its remote cache can't be reached or answers with an error, so the cache has to be served, with its store reachable, while Nx runs.",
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

// setupNx returns shell code that points Nx at the HTTP cache and turns Nx Cloud off. Nx asks Nx
// Cloud for its remote cache whenever the workspace is connected to it, as by an `nxCloudId` in
// `nx.json`, and only reads `NX_SELF_HOSTED_REMOTE_CACHE_SERVER` when it isn't.
func setupNx(httpAddress string) (string, error) {
	return fmt.Sprintf(`
[ -n "${NX_SELF_HOSTED_REMOTE_CACHE_SERVER:-}" ] || export NX_SELF_HOSTED_REMOTE_CACHE_SERVER='http://%s/nx'
[ -n "${NX_NO_CLOUD:-}" ] || export NX_NO_CLOUD=true
`, httpAddress), nil
}
