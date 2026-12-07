package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var setupCcacheCmd = &cobra.Command{
	Use:   "ccache",
	Short: "Point ccache's remote storage at the http cache, and CMake's compilers at ccache",
	Long:  "Point ccache's remote storage at the http cache, by exporting CCACHE_REMOTE_STORAGE, which overrides remote_storage in ccache's configuration. If ccache is installed, also export CMAKE_C_COMPILER_LAUNCHER and CMAKE_CXX_COMPILER_LAUNCHER, which make CMake compile C and C++ through it. Other builds only use ccache if they're told to, as with CC=\"ccache cc\".",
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
	var script strings.Builder

	script.WriteString(exportVariable("CCACHE_REMOTE_STORAGE", fmt.Sprintf("http://%s/ccache", httpAddress)))
	script.WriteString("if command -v ccache >/dev/null 2>&1; then\n")
	script.WriteString(exportVariable("CMAKE_C_COMPILER_LAUNCHER", "ccache"))
	script.WriteString(exportVariable("CMAKE_CXX_COMPILER_LAUNCHER", "ccache"))
	script.WriteString("fi\n")

	return script.String(), nil
}
