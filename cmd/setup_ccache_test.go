package cmd

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSetupCcache runs the printed shell code and checks that ccache's remote storage is exported
// as the HTTP cache's `/ccache` path, that CMake's compiler launchers are exported only where
// ccache is on `PATH`, that a variable that's already set is left as it is, and that a shell that
// exits on the first failure runs the code either way.
func TestSetupCcache(t *testing.T) {
	variables, err := setupCcache("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	script := shellCode(variables)

	bin := t.TempDir()

	if err := os.WriteFile(filepath.Join(bin, "ccache"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	script = "set -eu\n" + script +
		`printf '%s %s %s' "$CCACHE_REMOTE_STORAGE" "${CMAKE_C_COMPILER_LAUNCHER:-}" "${CMAKE_CXX_COMPILER_LAUNCHER:-}"`
	storage := "http://127.0.0.1:12321/ccache"

	for _, test := range []struct {
		name string
		env  []string
		want string
	}{
		{name: "installed", env: []string{"PATH=" + bin}, want: storage + " ccache ccache"},
		{name: "not installed", env: []string{"PATH=" + t.TempDir()}, want: storage + "  "},
		{
			name: "already set",
			env:  []string{"PATH=" + bin, "CCACHE_REMOTE_STORAGE=file:/cache", "CMAKE_C_COMPILER_LAUNCHER=/custom"},
			want: "file:/cache /custom ccache",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			command := exec.Command("/bin/sh", "-c", script)
			command.Env = test.env

			output, err := command.Output()
			if err != nil {
				t.Fatalf("%v running\n%s", err, script)
			}

			if string(output) != test.want {
				t.Fatalf("got %q, want %q", output, test.want)
			}
		})
	}
}

// TestSetupCcacheJSON checks that json has ccache's remote storage unless it's already set, and
// CMake's compiler launchers only where ccache is on `PATH` and they aren't already set.
func TestSetupCcacheJSON(t *testing.T) {
	variables, err := setupCcache("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	bin := commandDir(t, "ccache")
	storage := "http://127.0.0.1:12321/ccache"

	for _, test := range []struct {
		name string
		env  map[string]string
		want map[string]string
	}{
		{
			name: "installed",
			env:  map[string]string{"PATH": bin},
			want: map[string]string{
				"CCACHE_REMOTE_STORAGE":       storage,
				"CMAKE_C_COMPILER_LAUNCHER":   "ccache",
				"CMAKE_CXX_COMPILER_LAUNCHER": "ccache",
			},
		},
		{
			name: "not installed",
			env:  map[string]string{"PATH": t.TempDir()},
			want: map[string]string{"CCACHE_REMOTE_STORAGE": storage},
		},
		{
			name: "already set",
			env:  map[string]string{"PATH": bin, "CCACHE_REMOTE_STORAGE": "file:/cache", "CMAKE_C_COMPILER_LAUNCHER": "/custom"},
			want: map[string]string{"CMAKE_CXX_COMPILER_LAUNCHER": "ccache"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := resolveWith(t, variables, test.env); !maps.Equal(got, test.want) {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}
