package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

var setupSccacheCmd = &cobra.Command{
	Use:   "sccache",
	Short: "Write an sccache config that points sccache's cache at the http cache, and point Cargo's compiler at sccache",
	Long:  "Write an sccache config that points sccache's cache at the http cache, to ~/.build-cache/sccache.toml, and export SCCACHE_CONF, which points sccache at it. If sccache is installed, also export RUSTC_WRAPPER, which makes Cargo compile through it. Cargo compiles a workspace's own crates incrementally unless CARGO_INCREMENTAL=0, and sccache can't cache those, so by default only dependencies are cached.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		variables, err := setupSccache(httpAddress)
		cobra.CheckErr(err)

		cobra.CheckErr(setupFormat.write(cmd.OutOrStdout(), variables))
	},
}

func init() {
	setupCmd.AddCommand(setupSccacheCmd)
}

// setupSccache writes an sccache config that points it at the HTTP cache, and returns the
// variables that point sccache at it and Cargo at sccache.
func setupSccache(httpAddress string) ([]variable, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}

	path := filepath.Join(home, ".build-cache", "sccache.toml")

	config := fmt.Sprintf(`[cache.webdav]
endpoint = "http://%s/sccache"
disable_create_dir = true
`, httpAddress)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}

	if err := os.WriteFile(path, []byte(config), 0o644); err != nil {
		return nil, err
	}

	return []variable{
		{Name: "SCCACHE_CONF", Value: path},
		{Name: "RUSTC_WRAPPER", Value: "sccache", Command: "sccache"},
	}, nil
}
