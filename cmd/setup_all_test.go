package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSetupAll checks that every tool's file is written and that the printed shell code exports
// each variable, except one that's already set, even when a path needs quoting.
func TestSetupAll(t *testing.T) {
	home := filepath.Join(t.TempDir(), "it's home")
	t.Setenv("HOME", home)
	t.Setenv("GRADLE_USER_HOME", "")
	t.Setenv("XCODE_XCCONFIG_FILE", "")

	script, err := setupAll(
		"127.0.0.1:12322",
		"/usr/local/bin/build-cache",
		"127.0.0.1:12321",
		"/tmp/llvm.sock",
		"127.0.0.1:12323",
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, file := range []string{
		filepath.Join(home, ".bazelrc"),
		filepath.Join(home, ".build-cache", "bazelrc"),
		filepath.Join(home, ".build-cache", "bazelrc.8.7.0"),
		filepath.Join(home, ".build-cache", "metro.config.js"),
		filepath.Join(home, ".build-cache", "sccache.toml"),
		filepath.Join(home, ".build-cache", "xcode.xcconfig"),
		filepath.Join(home, ".gradle", "init.d", "build-cache.gradle"),
	} {
		if _, err := os.Stat(file); err != nil {
			t.Fatal(err)
		}
	}

	commandScript := script + `printf '%s\n' "$CCACHE_REMOTE_STORAGE" "$EXPO_OVERRIDE_METRO_CONFIG" "$NX_SELF_HOSTED_REMOTE_CACHE_SERVER" "$SCCACHE_CONF" "$SUPABASE_INTERNAL_IMAGE_REGISTRY" "$TURBO_API" "$TURBO_TEAM" "$TURBO_TOKEN" "$XCODE_XCCONFIG_FILE"`

	command := exec.Command("/bin/sh", "-c", commandScript)
	command.Env = []string{"XCODE_XCCONFIG_FILE=/custom.xcconfig"}

	output, err := command.Output()
	if err != nil {
		t.Fatalf("%v running\n%s", err, commandScript)
	}

	want := []string{
		"http://127.0.0.1:12321/ccache",
		filepath.Join(home, ".build-cache", "metro.config.js"),
		"http://127.0.0.1:12321/nx",
		filepath.Join(home, ".build-cache", "sccache.toml"),
		"127.0.0.1:12323/public.ecr.aws",
		"http://127.0.0.1:12321/turbo",
		"build-cache",
		"build-cache",
		"/custom.xcconfig",
	}

	if got := strings.Split(strings.TrimSuffix(string(output), "\n"), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
