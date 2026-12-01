package cmd

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"
)

var setupAllCmd = &cobra.Command{
	Use:   "all",
	Short: "Point every build tool at the cache, and print the shell code that sets their environment",
	Long:  "Point every build tool at the cache, the way each tool's own setup command does, and print the shell code that sets the environment variables some of them read, for eval \"$(build-cache setup all)\". A variable that's already set is left as it is. ccache is skipped if it isn't installed, and Bazel only reads its file once a bazelrc has a try-import of it.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		exports, err := setupAll(cmd.Context(), httpAddress, llvmSocket)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), exports)
	},
}

func init() {
	setupCmd.AddCommand(setupAllCmd)
}

func setupAll(ctx context.Context, httpAddress string, llvmSocket string) (string, error) {
	if _, err := setupBazel(httpAddress); err != nil {
		return "", err
	}

	if _, err := exec.LookPath("ccache"); err == nil {
		if err := setupCcache(ctx, httpAddress); err != nil {
			return "", err
		}
	}

	if _, err := setupGradle(httpAddress); err != nil {
		return "", err
	}

	metro, err := setupMetro(httpAddress)
	if err != nil {
		return "", err
	}

	sccache, err := setupSccache(httpAddress)
	if err != nil {
		return "", err
	}

	xcode, err := setupXcode(llvmSocket)
	if err != nil {
		return "", err
	}

	exports := [][2]string{
		{"EXPO_OVERRIDE_METRO_CONFIG", metro},
		{"SCCACHE_CONF", sccache},
		{"XCODE_XCCONFIG_FILE", xcode},
	}

	var script strings.Builder

	for _, export := range exports {
		fmt.Fprintf(&script, "[ -n \"${%s:-}\" ] || export %s=%s\n", export[0], export[0], shellQuote(export[1]))
	}

	return script.String(), nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
