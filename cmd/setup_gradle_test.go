package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSetupGradle checks that the init script lands in Gradle's user home, which `GRADLE_USER_HOME`
// overrides, turns the build cache on, and points at the HTTP cache.
func TestSetupGradle(t *testing.T) {
	home := t.TempDir()

	tests := []struct {
		name           string
		gradleUserHome string
		want           string
	}{
		{name: "default", want: filepath.Join(home, ".gradle", "init.d", "build-cache.gradle")},
		{name: "gradle user home", gradleUserHome: filepath.Join(home, "gradle"), want: filepath.Join(home, "gradle", "init.d", "build-cache.gradle")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("HOME", home)
			t.Setenv("GRADLE_USER_HOME", test.gradleUserHome)

			variables, err := setupGradle("127.0.0.1:12321")
			if err != nil {
				t.Fatal(err)
			}

			if len(variables) != 0 {
				t.Fatalf("got %v, want no variables", variables)
			}

			script, err := os.ReadFile(test.want)
			if err != nil {
				t.Fatal(err)
			}

			if !strings.Contains(string(script), `url = "http://127.0.0.1:12321/gradle/"`) {
				t.Fatalf("got script %q, want it to point at the http cache", script)
			}

			if !strings.Contains(string(script), "gradle.startParameter.buildCacheEnabled = true") {
				t.Fatalf("got script %q, want it to turn the build cache on", script)
			}
		})
	}
}
