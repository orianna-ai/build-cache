package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSetupBazel checks that the bazelrc lands in `~/.build-cache` and points Bazel's remote cache
// at the HTTP cache, that it has a Bazel that can lose its gRPC cache without failing a build
// import a second one that points it at the Bazel cache, and that `~/.bazelrc` imports the first
// exactly once, after whatever it had.
func TestSetupBazel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := os.WriteFile(filepath.Join(home, ".bazelrc"), []byte("build --jobs=8"), 0o644); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		variables, err := setupBazel("127.0.0.1:12322", "127.0.0.1:12321")
		if err != nil {
			t.Fatal(err)
		}

		if len(variables) != 0 {
			t.Fatalf("got %v, want no variables", variables)
		}
	}

	path := filepath.Join(home, ".build-cache", "bazelrc")

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	want := "build --remote_cache=http://127.0.0.1:12321/bazel\ntry-import-if-bazel-version >=8.7.0 " + path + ".8.7.0\n"
	if string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	got, err = os.ReadFile(path + ".8.7.0")
	if err != nil {
		t.Fatal(err)
	}

	want = `common --remote_cache=grpc://127.0.0.1:12322
build --remote_cache=grpc://127.0.0.1:12322
common --experimental_remote_downloader=grpc://127.0.0.1:12322
common --experimental_remote_downloader_local_fallback
common --remote_local_fallback
common --incompatible_remote_local_fallback_for_remote_cache
`
	if string(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}

	got, err = os.ReadFile(filepath.Join(home, ".bazelrc"))
	if err != nil {
		t.Fatal(err)
	}

	if want := "build --jobs=8\ntry-import " + path + "\n"; string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
