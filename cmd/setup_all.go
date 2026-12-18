package cmd

import (
	"github.com/spf13/cobra"
)

var setupAllCmd = &cobra.Command{
	Use:   "all",
	Short: "Point every build tool at the cache",
	Long:  "Point every build tool at the cache, the way each tool's own setup command does, and print the variables they all set, in the same order. With --format shell, the default, that's the shell code each prints, for eval \"$(build-cache setup all)\". With --format json, it's a JSON object of the environment variables to set, already resolved against the current environment: variables already set, or whose command isn't installed, are left out. In Python: os.environ.update(json.loads(subprocess.check_output([\"build-cache\", \"setup\", \"all\", \"--format\", \"json\"])))",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		setups, err := setupAll(bazelAddress, executable(), httpAddress, llvmSocket)
		cobra.CheckErr(err)

		cobra.CheckErr(setupFormat.write(cmd.OutOrStdout(), setups...))
	},
}

func init() {
	setupCmd.AddCommand(setupAllCmd)
}

// setupAll sets up every build tool, and returns the variables of each, in order.
func setupAll(bazelAddress string, executable string, httpAddress string, llvmSocket string) ([][]variable, error) {
	setups := []func() ([]variable, error){
		func() ([]variable, error) { return setupBazel(bazelAddress, httpAddress) },
		func() ([]variable, error) { return setupCcache(httpAddress) },
		func() ([]variable, error) { return setupGo(executable) },
		func() ([]variable, error) { return setupGradle(httpAddress) },
		func() ([]variable, error) { return setupMetro(httpAddress) },
		func() ([]variable, error) { return setupNx(httpAddress) },
		func() ([]variable, error) { return setupSccache(httpAddress) },
		func() ([]variable, error) { return setupTurbo(httpAddress) },
		func() ([]variable, error) { return setupXcode(llvmSocket) },
	}

	variables := make([][]variable, 0, len(setups))

	for _, setup := range setups {
		setupVariables, err := setup()
		if err != nil {
			return nil, err
		}

		variables = append(variables, setupVariables)
	}

	return variables, nil
}
