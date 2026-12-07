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
		script, err := setupBazel("127.0.0.1:12322", "127.0.0.1:12321", false)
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

// TestSetupBazelRemoteDownloader checks that with the remote downloader, the bazelrc points both
// Bazel's remote cache and its remote downloader at the Bazel cache, with the options that keep a
// cache that can't be reached from failing a build.
func TestSetupBazelRemoteDownloader(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if _, err := setupBazel("127.0.0.1:12322", "127.0.0.1:12321", true); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(home, ".build-cache", "bazelrc"))
	if err != nil {
		t.Fatal(err)
	}

	want := `common --remote_cache=grpc://127.0.0.1:12322
common --experimental_remote_downloader=grpc://127.0.0.1:12322
common --experimental_remote_downloader_local_fallback
common --remote_local_fallback
common --incompatible_remote_local_fallback_for_remote_cache
`

	if string(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}
