package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSetupBazel checks that the bazelrc lands in `~/.build-cache` and points Bazel's remote cache
// at the HTTP cache.
func TestSetupBazel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	path, err := setupBazel("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(home, ".build-cache", "bazelrc"); path != want {
		t.Fatalf("got %s, want %s", path, want)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if want := "build --remote_cache=http://127.0.0.1:12321/bazel\n"; string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
