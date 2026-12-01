package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

var setupBazelCmd = &cobra.Command{
	Use:   "bazel",
	Short: "Write a bazelrc that points Bazel's remote cache at the http cache",
	Long:  "Write a bazelrc that points Bazel's remote cache at the http cache, to ~/.build-cache/bazelrc. Bazel only reads it when a bazelrc it already reads imports it, for example with try-import in ~/.bazelrc.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		path, err := setupBazel(httpAddress)
		cobra.CheckErr(err)

		fmt.Fprintln(cmd.OutOrStdout(), path)
	},
}

func init() {
	setupCmd.AddCommand(setupBazelCmd)
}

func setupBazel(httpAddress string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	path := filepath.Join(home, ".build-cache", "bazelrc")

	bazelrc := fmt.Sprintf("build --remote_cache=http://%s/bazel\n", httpAddress)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}

	if err := os.WriteFile(path, []byte(bazelrc), 0o644); err != nil {
		return "", err
	}

	return path, nil
}
