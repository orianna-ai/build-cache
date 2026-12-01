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

	path, err := setupMetro("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(home, ".build-cache", "metro.config.js"); path != want {
		t.Fatalf("got %s, want %s", path, want)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		`await loadConfig({ cwd: projectRoot })`,
		`new BuildCacheStore({ endpoint: "http://127.0.0.1:12321/metro" })`,
	} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("got\n%s\nwant it to contain %s", got, want)
		}
	}
}
