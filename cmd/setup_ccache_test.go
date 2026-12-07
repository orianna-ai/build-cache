package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSetupCcache checks that ccache's remote storage is exported as the HTTP cache's `/ccache`
// path, and CMake's compiler launchers as ccache.
func TestSetupCcache(t *testing.T) {
	script, err := setupCcache("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	want := "[ -n \"${CCACHE_REMOTE_STORAGE:-}\" ] || export CCACHE_REMOTE_STORAGE='http://127.0.0.1:12321/ccache'\n" +
		"if command -v ccache >/dev/null 2>&1; then\n" +
		"[ -n \"${CMAKE_C_COMPILER_LAUNCHER:-}\" ] || export CMAKE_C_COMPILER_LAUNCHER='ccache'\n" +
		"[ -n \"${CMAKE_CXX_COMPILER_LAUNCHER:-}\" ] || export CMAKE_CXX_COMPILER_LAUNCHER='ccache'\n" +
		"fi\n"

	if script != want {
		t.Fatalf("got %q, want %q", script, want)
	}
}

// TestSetupCcacheLaunchers checks that CMake's compiler launchers are exported only where ccache is
// on `PATH`, that one that's already set is left as it is, and that a shell that exits on the first
// failure runs the code either way.
func TestSetupCcacheLaunchers(t *testing.T) {
	script, err := setupCcache("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()

	if err := os.WriteFile(filepath.Join(bin, "ccache"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	script = "set -eu\n" + script + `printf '%s %s' "${CMAKE_C_COMPILER_LAUNCHER:-}" "${CMAKE_CXX_COMPILER_LAUNCHER:-}"`

	for _, test := range []struct {
		name string
		env  []string
		want string
	}{
		{name: "installed", env: []string{"PATH=" + bin}, want: "ccache ccache"},
		{name: "not installed", env: []string{"PATH=" + t.TempDir()}, want: " "},
		{name: "already set", env: []string{"PATH=" + bin, "CMAKE_C_COMPILER_LAUNCHER=/custom"}, want: "/custom ccache"},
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
