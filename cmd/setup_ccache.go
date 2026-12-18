package cmd

import (
	"github.com/spf13/cobra"
)

var setupCcacheCmd = &cobra.Command{
	Use:   "ccache",
	Short: "Point ccache's remote storage at the http cache, and CMake's compilers at ccache",
	Long:  "Point ccache's remote storage at the http cache, by exporting CCACHE_REMOTE_STORAGE, which overrides remote_storage in ccache's configuration. If ccache is installed, also export CMAKE_C_COMPILER_LAUNCHER and CMAKE_CXX_COMPILER_LAUNCHER, which make CMake compile C and C++ through it. Other builds only use ccache if they're told to, as with CC=\"ccache cc\".",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		variables, err := setupCcache(httpAddress)
		cobra.CheckErr(err)

		cobra.CheckErr(setupFormat.write(cmd.OutOrStdout(), variables))
	},
}

func init() {
	setupCmd.AddCommand(setupCcacheCmd)
}

// setupCcache returns the variables that point ccache, and CMake through it, at the HTTP cache.
func setupCcache(httpAddress string) ([]variable, error) {
	return []variable{
		{Name: "CCACHE_REMOTE_STORAGE", Value: "http://" + httpAddress + "/ccache"},
		{Name: "CMAKE_C_COMPILER_LAUNCHER", Value: "ccache", Command: "ccache"},
		{Name: "CMAKE_CXX_COMPILER_LAUNCHER", Value: "ccache", Command: "ccache"},
	}, nil
}
