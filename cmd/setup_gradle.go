package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

var setupGradleCmd = &cobra.Command{
	Use:   "gradle",
	Short: "Point Gradle's remote build cache at the http cache",
	Long:  "Turn on Gradle's build cache and point its remote cache at the http cache, with an init script in the init.d directory of Gradle's user home. It sets no environment variables.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		variables, err := setupGradle(httpAddress)
		cobra.CheckErr(err)

		cobra.CheckErr(setupFormat.write(cmd.OutOrStdout(), variables))
	},
}

func init() {
	setupCmd.AddCommand(setupGradleCmd)
}

// setupGradle writes the init script that points Gradle at the HTTP cache. It sets no variables.
func setupGradle(httpAddress string) ([]variable, error) {
	home := os.Getenv("GRADLE_USER_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}

		home = filepath.Join(userHome, ".gradle")
	}

	path := filepath.Join(home, "init.d", "build-cache.gradle")

	script := fmt.Sprintf(`gradle.startParameter.buildCacheEnabled = true

gradle.settingsEvaluated { settings ->
	settings.buildCache {
		remote(HttpBuildCache) {
			url = "http://%s/gradle/"
			allowInsecureProtocol = true
			push = true
		}
	}
}
`, httpAddress)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}

	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		return nil, err
	}

	return nil, nil
}
