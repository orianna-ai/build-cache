package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestSetupBazel checks that the bazelrc lands in `~/.build-cache` and points Bazel's remote cache
// at the HTTP cache, and that `~/.bazelrc` imports it exactly once, after whatever it had.
func TestSetupBazel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())

	if err := os.WriteFile(filepath.Join(home, ".bazelrc"), []byte("build --jobs=8"), 0o644); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		script, err := setupBazel(context.Background(), "127.0.0.1:12322", "127.0.0.1:12321")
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

// TestSetupBazelRemoteDownloader checks that for a Bazel that can lose its gRPC cache without
// failing a build, the bazelrc points both its remote cache and its remote downloader at the Bazel
// cache, with the options that keep a cache that can't be reached from failing a build, and that
// for any other Bazel it points the remote cache at the HTTP cache.
func TestSetupBazelRemoteDownloader(t *testing.T) {
	remote := `common --remote_cache=grpc://127.0.0.1:12322
common --experimental_remote_downloader=grpc://127.0.0.1:12322
common --experimental_remote_downloader_local_fallback
common --remote_local_fallback
common --incompatible_remote_local_fallback_for_remote_cache
`
	local := "build --remote_cache=http://127.0.0.1:12321/bazel\n"

	for _, test := range []struct {
		name  string
		bazel string
		want  string
	}{
		{name: "supported", bazel: "echo bazel 8.9.0", want: remote},
		{name: "first supported", bazel: "echo bazel 8.6.0rc1", want: remote},
		{name: "later major", bazel: "echo bazel 9.0.0", want: remote},
		{name: "older minor", bazel: "echo bazel 8.5.1", want: local},
		{name: "older major", bazel: "echo bazel 7.9.0", want: local},
		{name: "not a version", bazel: "echo bazel no_version", want: local},
		{name: "something else", bazel: "echo 8.9.0", want: local},
		{name: "fails", bazel: "echo bazel 8.9.0; exit 1", want: local},
		{name: "not installed", want: local},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)

			path := t.TempDir()
			t.Setenv("PATH", path+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")

			if test.bazel != "" {
				script := "#!/bin/sh\n[ \"$1\" = --version ] || exit 2\n" + test.bazel + "\n"

				if err := os.WriteFile(filepath.Join(path, "bazel"), []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
			}

			if _, err := setupBazel(context.Background(), "127.0.0.1:12322", "127.0.0.1:12321"); err != nil {
				t.Fatal(err)
			}

			got, err := os.ReadFile(filepath.Join(home, ".build-cache", "bazelrc"))
			if err != nil {
				t.Fatal(err)
			}

			if string(got) != test.want {
				t.Fatalf("got\n%s\nwant\n%s", got, test.want)
			}
		})
	}
}
