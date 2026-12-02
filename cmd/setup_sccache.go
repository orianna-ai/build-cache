package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

var setupSccacheCmd = &cobra.Command{
	Use:   "sccache",
	Short: "Write an sccache config that points sccache's cache at the http cache",
	Long:  "Write an sccache config that points sccache's cache at the http cache, to ~/.build-cache/sccache.toml, and export SCCACHE_CONF, which points sccache at it.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupSccache(httpAddress)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupSccacheCmd)
}

func setupSccache(httpAddress string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	path := filepath.Join(home, ".build-cache", "sccache.toml")

	config := fmt.Sprintf(`[cache.webdav]
endpoint = "http://%s/sccache"
disable_create_dir = true
`, httpAddress)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}

	if err := os.WriteFile(path, []byte(config), 0o644); err != nil {
		return "", err
	}

	return exportVariable("SCCACHE_CONF", path), nil
}
