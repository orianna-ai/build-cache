package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

var setupMetroCmd = &cobra.Command{
	Use:   "metro",
	Short: "Write a Metro config that adds the http cache to a project's cache stores",
	Long:  "Write a Metro config that loads the project's own Metro config and adds the http cache to its cache stores, to ~/.build-cache/metro.config.js, and export EXPO_OVERRIDE_METRO_CONFIG, which points Expo at it. Metro has no global config, so other builds only use it through --config ~/.build-cache/metro.config.js.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		variables, err := setupMetro(httpAddress)
		cobra.CheckErr(err)

		cobra.CheckErr(setupFormat.write(cmd.OutOrStdout(), variables))
	},
}

func init() {
	setupCmd.AddCommand(setupMetroCmd)
}

// setupMetro writes a Metro config that adds the HTTP cache to a project's own config, and returns
// the variable that points Expo at it.
func setupMetro(httpAddress string) ([]variable, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}

	path := filepath.Join(home, ".build-cache", "metro.config.js")

	config := fmt.Sprintf(`const projectRoot = process.cwd();

const { HttpStore } = require(require.resolve("metro-cache", { paths: [projectRoot] }));
const { loadConfig } = require(require.resolve("metro-config", { paths: [projectRoot] }));

class BuildCacheStore extends HttpStore {
  async get(key) {
    try {
      return await super.get(key);
    } catch {
      return null;
    }
  }
}

module.exports = (async () => {
  const config = await loadConfig({ cwd: projectRoot });

  return {
    ...config,
    cacheStores: [...config.cacheStores, new BuildCacheStore({ endpoint: "http://%s/metro" })],
  };
})();
`, httpAddress)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}

	if err := os.WriteFile(path, []byte(config), 0o644); err != nil {
		return nil, err
	}

	return []variable{{Name: "EXPO_OVERRIDE_METRO_CONFIG", Value: path}}, nil
}
