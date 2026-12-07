package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSetupBazel checks that the system bazelrc sets Bazel's remote cache as a common option on
// one line, replaced when the address changes, and that what older versions added to
// `~/.bazelrc` is removed.
func TestSetupBazel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	systemBazelrc = filepath.Join(t.TempDir(), "bazel.bazelrc")
	t.Cleanup(func() { systemBazelrc = "/etc/bazel.bazelrc" })

	writeTestFile(t, systemBazelrc, "build --jobs=8")
	writeTestFile(t, filepath.Join(home, ".bazelrc"), "build --jobs=4\ntry-import "+filepath.Join(home, ".build-cache", "bazelrc")+"\n")

	for _, address := range []string{"127.0.0.1:1", "127.0.0.1:12321", "127.0.0.1:12321"} {
		script, err := setupBazel(address)
		if err != nil {
			t.Fatal(err)
		}

		if script != "" {
			t.Fatalf("got %q, want no shell code", script)
		}
	}

	checkTestFile(t, systemBazelrc, "build --jobs=8\ncommon --remote_cache=http://127.0.0.1:12321/bazel\n")
	checkTestFile(t, filepath.Join(home, ".bazelrc"), "build --jobs=4\n")
}

// TestSetupBazelUserFallback checks that `~/.bazelrc` sets the cache when the system bazelrc can't
// be written.
func TestSetupBazelUserFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	systemBazelrc = filepath.Join(t.TempDir(), "missing", "bazel.bazelrc")
	t.Cleanup(func() { systemBazelrc = "/etc/bazel.bazelrc" })

	if _, err := setupBazel("127.0.0.1:12321"); err != nil {
		t.Fatal(err)
	}

	checkTestFile(t, filepath.Join(home, ".bazelrc"), "common --remote_cache=http://127.0.0.1:12321/bazel\n")
}

func writeTestFile(t *testing.T, path string, contents string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func checkTestFile(t *testing.T, path string, want string) {
	t.Helper()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != want {
		t.Fatalf("%s: got %q, want %q", path, got, want)
	}
}
