package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSetupMetro checks that the config lands in `~/.build-cache` and adds a store for the HTTP
// cache to the project's own config.
func TestSetupMetro(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	script, err := setupMetro("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(home, ".build-cache", "metro.config.js")

	if want := "\n[ -n \"${EXPO_OVERRIDE_METRO_CONFIG:-}\" ] || export EXPO_OVERRIDE_METRO_CONFIG=\"$HOME/.build-cache/metro.config.js\"\n"; script != want {
		t.Fatalf("got %q, want %q", script, want)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		`await loadConfig({ cwd: projectRoot })`,
		"} catch {\n      return null;\n    }",
		`new BuildCacheStore({ endpoint: "http://127.0.0.1:12321/metro" })`,
	} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("got\n%s\nwant it to contain %s", got, want)
		}
	}
}
