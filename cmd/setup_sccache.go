package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

var setupSccacheCmd = &cobra.Command{
	Use:   "sccache",
	Short: "Write an sccache config that points sccache's cache at the http cache, and point Cargo's compiler at sccache",
	Long:  "Write an sccache config that points sccache's cache at the http cache, to ~/.build-cache/sccache.toml, and export SCCACHE_CONF, which points sccache at it. If sccache is installed, also export RUSTC_WRAPPER, which makes Cargo compile through it. Cargo compiles a workspace's own crates incrementally unless CARGO_INCREMENTAL=0, and sccache can't cache those, so by default only dependencies are cached.",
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

	var script strings.Builder

	script.WriteString(exportVariable("SCCACHE_CONF", path))
	script.WriteString("if command -v sccache >/dev/null 2>&1; then\n")
	script.WriteString(exportVariable("RUSTC_WRAPPER", "sccache"))
	script.WriteString("fi\n")

	return script.String(), nil
}
