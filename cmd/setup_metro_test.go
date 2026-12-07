package cmd

import (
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

	script, err := setupMetro("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(home, ".build-cache", "metro.config.js")

	shell := "set -eu\n" + script + `printf '%s' "$EXPO_OVERRIDE_METRO_CONFIG"`

	for _, test := range []struct {
		name string
		env  []string
		want string
	}{
		{name: "unset", want: path},
		{name: "already set", env: []string{"EXPO_OVERRIDE_METRO_CONFIG=/custom.js"}, want: "/custom.js"},
	} {
		t.Run(test.name, func(t *testing.T) {
			command := exec.Command("/bin/sh", "-c", shell)
			command.Env = append(test.env, "HOME="+home)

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
