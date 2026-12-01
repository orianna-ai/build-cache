package setup

import (
	"fmt"
	"os"
	"path/filepath"
)

// Gradle points Gradle's remote build cache at the HTTP cache on `httpAddress`, for every build
// the current user runs. It writes an init script to the `init.d` directory of Gradle's user home,
// which is `GRADLE_USER_HOME` or `~/.gradle`, replacing any it wrote before. It returns the
// script's path.
func Gradle(httpAddress string) (string, error) {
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
