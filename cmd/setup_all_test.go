package cmd

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

	setups, err := setupAll("127.0.0.1:12322", "/usr/local/bin/build-cache", "127.0.0.1:12321", "/tmp/llvm.sock")
	if err != nil {
		t.Fatal(err)
	}

	var script strings.Builder

	if err := formatShell.write(&script, setups...); err != nil {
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

	commandScript := script.String() + `printf '%s\n' "$CCACHE_REMOTE_STORAGE" "$EXPO_OVERRIDE_METRO_CONFIG" "$NX_SELF_HOSTED_REMOTE_CACHE_SERVER" "$SCCACHE_CONF" "$TURBO_API" "$TURBO_TEAM" "$TURBO_TOKEN" "$XCODE_XCCONFIG_FILE"`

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
		"http://127.0.0.1:12321/turbo",
		"build-cache",
		"build-cache",
		"/custom.xcconfig",
	}

	if got := strings.Split(strings.TrimSuffix(string(output), "\n"), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestSetupAllShell checks the shell code setup all prints, line for line.
func TestSetupAllShell(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GRADLE_USER_HOME", "")
	t.Setenv("XCODE_XCCONFIG_FILE", "")

	setups, err := setupAll("127.0.0.1:12322", "/usr/local/bin/build-cache", "127.0.0.1:12321", "/tmp/llvm.sock")
	if err != nil {
		t.Fatal(err)
	}

	var got strings.Builder

	if err := formatShell.write(&got, setups...); err != nil {
		t.Fatal(err)
	}

	want := fmt.Sprintf(`
[ -n "${CCACHE_REMOTE_STORAGE:-}" ] || export CCACHE_REMOTE_STORAGE=http://127.0.0.1:12321/ccache
if command -v ccache >/dev/null 2>&1; then
	[ -n "${CMAKE_C_COMPILER_LAUNCHER:-}" ] || export CMAKE_C_COMPILER_LAUNCHER=ccache
	[ -n "${CMAKE_CXX_COMPILER_LAUNCHER:-}" ] || export CMAKE_CXX_COMPILER_LAUNCHER=ccache
fi

[ -n "${GOCACHEPROG:-}" ] || export GOCACHEPROG=''"'"'/usr/local/bin/build-cache'"'"' client go'

[ -n "${EXPO_OVERRIDE_METRO_CONFIG:-}" ] || export EXPO_OVERRIDE_METRO_CONFIG=%[1]s/.build-cache/metro.config.js

[ -n "${NX_SELF_HOSTED_REMOTE_CACHE_SERVER:-}" ] || export NX_SELF_HOSTED_REMOTE_CACHE_SERVER=http://127.0.0.1:12321/nx
[ -n "${NX_NO_CLOUD:-}" ] || export NX_NO_CLOUD=true

[ -n "${SCCACHE_CONF:-}" ] || export SCCACHE_CONF=%[1]s/.build-cache/sccache.toml
if command -v sccache >/dev/null 2>&1; then
	[ -n "${RUSTC_WRAPPER:-}" ] || export RUSTC_WRAPPER=sccache
fi

[ -n "${TURBO_API:-}" ] || export TURBO_API=http://127.0.0.1:12321/turbo
[ -n "${TURBO_TEAM:-}" ] || export TURBO_TEAM=build-cache
[ -n "${TURBO_TOKEN:-}" ] || export TURBO_TOKEN=build-cache

[ -n "${XCODE_XCCONFIG_FILE:-}" ] || export XCODE_XCCONFIG_FILE=%[1]s/.build-cache/xcode.xcconfig
`, home)

	if got.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", got.String(), want)
	}
}

// TestSetupAllFormatsAgree checks that the variables json prints are exactly those that eval of
// the shell code changes, for the same environment and PATH.
func TestSetupAllFormatsAgree(t *testing.T) {
	home := filepath.Join(t.TempDir(), "it's home")
	t.Setenv("HOME", home)
	t.Setenv("GRADLE_USER_HOME", "")
	t.Setenv("XCODE_XCCONFIG_FILE", "")

	setups, err := setupAll("127.0.0.1:12322", "/usr/local/bin/build-cache", "127.0.0.1:12321", "/tmp/llvm.sock")
	if err != nil {
		t.Fatal(err)
	}

	var script strings.Builder

	if err := formatShell.write(&script, setups...); err != nil {
		t.Fatal(err)
	}

	variables := slices.Concat(setups...)
	tools := commandDir(t, "ccache", "sccache")

	for _, test := range []struct {
		name string
		env  map[string]string
	}{
		{name: "bare", env: map[string]string{"PATH": t.TempDir()}},
		{name: "tools installed", env: map[string]string{"PATH": tools}},
		{
			name: "some already set",
			env: map[string]string{
				"PATH":                      tools,
				"GOCACHEPROG":               "/custom",
				"CMAKE_C_COMPILER_LAUNCHER": "/custom",
				"TURBO_TEAM":                "team",
				"NX_NO_CLOUD":               "",
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			resolved := resolveWith(t, variables, test.env)

			shell := map[string]string{}

			for _, variable := range variables {
				value := evalShell(t, script.String(), test.env, variable.Name)
				if value != test.env[variable.Name] {
					shell[variable.Name] = value
				}
			}

			if !maps.Equal(resolved, shell) {
				t.Fatalf("got json %v, want what eval sets, %v", resolved, shell)
			}
		})
	}
}

// evalShell evals `script` in a shell with only `env` set, and returns the variable `name` after.
func evalShell(t *testing.T, script string, env map[string]string, name string) string {
	t.Helper()

	command := exec.Command("/bin/sh", "-c", `eval "$SCRIPT"; printf '%s' "${`+name+`:-}"`)

	command.Env = []string{"SCRIPT=" + script}
	for name, value := range env {
		command.Env = append(command.Env, name+"="+value)
	}

	output, err := command.Output()
	if err != nil {
		t.Fatalf("%v running\n%s", err, script)
	}

	return string(output)
}
