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
	Long:  "Write a Metro config that loads the project's own Metro config and adds the http cache to its cache stores, to ~/.build-cache/metro.config.js. Metro has no global config, so builds only use it through --config, or EXPO_OVERRIDE_METRO_CONFIG with Expo.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		path, err := setupMetro(httpAddress)
		cobra.CheckErr(err)

		fmt.Fprintln(cmd.OutOrStdout(), path)
	},
}

func init() {
	setupCmd.AddCommand(setupMetroCmd)
}

func setupMetro(httpAddress string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	path := filepath.Join(home, ".build-cache", "metro.config.js")

	config := fmt.Sprintf(`const projectRoot = process.cwd();

const { HttpStore } = require(require.resolve("metro-cache", { paths: [projectRoot] }));
const { loadConfig } = require(require.resolve("metro-config", { paths: [projectRoot] }));

class BuildCacheStore extends HttpStore {
  async get(key) {
    try {
      return await super.get(key);
    } catch (error) {
      if (error instanceof HttpStore.HttpError || error instanceof HttpStore.NetworkError) {
        return null;
      }
      throw error;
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
		return "", err
	}

	if err := os.WriteFile(path, []byte(config), 0o644); err != nil {
		return "", err
	}

	return path, nil
}
