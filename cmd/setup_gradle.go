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
	Long:  "Point Gradle's remote build cache at the http cache, with an init script in the init.d directory of Gradle's user home.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		path, err := setupGradle(setupHTTPAddress)
		cobra.CheckErr(err)

		cmd.Printf("wrote %s\n", path)
	},
}

func init() {
	setupCmd.AddCommand(setupGradleCmd)
}

// setupGradle points Gradle's remote build cache at the HTTP cache on `httpAddress`, for every build
// the current user runs. It writes an init script to the `init.d` directory of Gradle's user home,
// which is `GRADLE_USER_HOME` or `~/.gradle`, replacing any it wrote before. It returns the
// script's path.
func setupGradle(httpAddress string) (string, error) {
	home := os.Getenv("GRADLE_USER_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}

		home = filepath.Join(userHome, ".gradle")
	}

	path := filepath.Join(home, "init.d", "build-cache.gradle")

	script := fmt.Sprintf(`gradle.settingsEvaluated { settings ->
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
		return "", err
	}

	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		return "", err
	}

	return path, nil
}
