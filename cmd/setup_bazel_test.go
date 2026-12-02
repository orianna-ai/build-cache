package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSetupBazel checks that the bazelrc lands in `~/.build-cache` and points Bazel's remote cache
// at the HTTP cache, and that `~/.bazelrc` imports it exactly once, after whatever it had.
func TestSetupBazel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := os.WriteFile(filepath.Join(home, ".bazelrc"), []byte("build --jobs=8"), 0o644); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		script, err := setupBazel("127.0.0.1:12321")
		if err != nil {
			t.Fatal(err)
		}

		if script != "" {
			t.Fatalf("got %q, want no shell code", script)
		}
	}

	path := filepath.Join(home, ".build-cache", "bazelrc")

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if want := "build --remote_cache=http://127.0.0.1:12321/bazel\n"; string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	got, err = os.ReadFile(filepath.Join(home, ".bazelrc"))
	if err != nil {
		t.Fatal(err)
	}

	if want := "build --jobs=8\ntry-import " + path + "\n"; string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
