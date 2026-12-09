package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"al.essio.dev/pkg/shellescape"
	"github.com/spf13/cobra"
)

var setupMetroCmd = &cobra.Command{
	Use:   "metro",
	Short: "Write a Metro config that adds the http cache to a project's cache stores",
	Long:  "Write a Metro config that loads the project's own Metro config and adds the http cache to its cache stores, to ~/.build-cache/metro.config.js, and export EXPO_OVERRIDE_METRO_CONFIG, which points Expo at it. Metro has no global config, so other builds only use it through --config ~/.build-cache/metro.config.js.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupMetro(httpAddress)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupMetroCmd)
}

// setupMetro writes a Metro config that adds the HTTP cache to a project's own config, and returns
// the shell code that points Expo at it.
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
		return "", err
	}

	if err := os.WriteFile(path, []byte(config), 0o644); err != nil {
		return "", err
	}

	return fmt.Sprintf(`
[ -n "${EXPO_OVERRIDE_METRO_CONFIG:-}" ] || export EXPO_OVERRIDE_METRO_CONFIG=%s
`, shellescape.Quote(path)), nil
}
