package cmd

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSetupMetro checks that the config lands in `~/.build-cache` and adds a store for the HTTP
// cache to the project's own config, and that running the printed shell code exports it as Expo's
// Metro config unless one is already set.
func TestSetupMetro(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	variables, err := setupMetro("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	script := shellCode(variables)

	path := filepath.Join(home, ".build-cache", "metro.config.js")

	shell := "set -eu\n" + script + `printf '%s' "$EXPO_OVERRIDE_METRO_CONFIG"`

	for _, test := range []struct {
		name string
		env  []string
		want string
	}{
		{name: "unset", env: []string{}, want: path},
		{name: "already set", env: []string{"EXPO_OVERRIDE_METRO_CONFIG=/custom.js"}, want: "/custom.js"},
	} {
		t.Run(test.name, func(t *testing.T) {
			command := exec.Command("/bin/sh", "-c", shell)
			command.Env = test.env

			output, err := command.Output()
			if err != nil {
				t.Fatalf("%v running\n%s", err, shell)
			}

			if string(output) != test.want {
				t.Fatalf("got %q, want %q", output, test.want)
			}
		})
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

// TestSetupMetroJSON checks that json has Expo's Metro config as build-cache's, and leaves out a variable that's already set.
func TestSetupMetroJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	variables, err := setupMetro("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name string
		env  map[string]string
		want map[string]string
	}{
		{
			name: "unset",
			want: map[string]string{"EXPO_OVERRIDE_METRO_CONFIG": filepath.Join(home, ".build-cache", "metro.config.js")},
		},
		{name: "already set", env: map[string]string{"EXPO_OVERRIDE_METRO_CONFIG": "/custom.js"}, want: map[string]string{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := resolveWith(t, variables, test.env); !maps.Equal(got, test.want) {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}
