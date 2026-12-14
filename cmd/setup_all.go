package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var setupAllCmd = &cobra.Command{
	Use:   "all",
	Short: "Point every build tool at the cache",
	Long:  "Point every build tool at the cache, the way each tool's own setup command does, and print the shell code they all print, for eval \"$(build-cache setup all)\".",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupAll(bazelAddress, executable(), httpAddress, llvmSocket, registryAddress)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupAllCmd)
}

// setupAll sets up every build tool, and returns their shell code together.
func setupAll(
	bazelAddress string,
	executable string,
	httpAddress string,
	llvmSocket string,
	registryAddress string,
) (string, error) {
	setups := []func() (string, error){
		func() (string, error) { return setupBazel(bazelAddress, httpAddress) },
		func() (string, error) { return setupCcache(httpAddress) },
		func() (string, error) { return setupGo(executable) },
		func() (string, error) { return setupGradle(httpAddress) },
		func() (string, error) { return setupMetro(httpAddress) },
		func() (string, error) { return setupNx(httpAddress) },
		func() (string, error) { return setupSccache(httpAddress) },
		func() (string, error) { return setupSupabase(registryAddress) },
		func() (string, error) { return setupTurbo(httpAddress) },
		func() (string, error) { return setupXcode(llvmSocket) },
	}

	var script strings.Builder

	for _, setup := range setups {
		output, err := setup()
		if err != nil {
			return "", err
		}

		script.WriteString(output)
	}

	return script.String(), nil
}
