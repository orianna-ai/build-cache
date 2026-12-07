package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSetupXcode checks that the xcconfig lands in `~/.build-cache`, turns on the compilation
// cache, and points it at the LLVM socket, and that running the printed shell code exports it as
// Xcode's xcconfig unless one is already set.
func TestSetupXcode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XCODE_XCCONFIG_FILE", "")

	script, err := setupXcode("/tmp/llvm.sock")
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(home, ".build-cache", "xcode.xcconfig")

	shell := "set -eu\n" + script + `printf '%s' "$XCODE_XCCONFIG_FILE"`

	for _, test := range []struct {
		name string
		env  []string
		want string
	}{
		{name: "unset", want: path},
		{name: "already set", env: []string{"XCODE_XCCONFIG_FILE=/custom.xcconfig"}, want: "/custom.xcconfig"},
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

	want := `COMPILATION_CACHE_ENABLE_CACHING = YES
COMPILATION_CACHE_ENABLE_DETACHED_KEY_QUERIES = YES
COMPILATION_CACHE_ENABLE_INTEGRATED_QUERIES = YES
COMPILATION_CACHE_ENABLE_PLUGIN = YES
COMPILATION_CACHE_REMOTE_SERVICE_PATH = /tmp/llvm.sock
`

	if string(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

// TestSetupXcodeInclude checks that when XCODE_XCCONFIG_FILE is already set, the file it names
// gets an optional include of build-cache's xcconfig at the end, exactly once, after its own
// settings, and that nothing is exported.
func TestSetupXcodeInclude(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	tests := []struct {
		name     string
		contents string
		want     string
	}{
		{name: "existing", contents: "ARCHS = arm64\n", want: "ARCHS = arm64\n"},
		{name: "no trailing newline", contents: "ARCHS = arm64", want: "ARCHS = arm64\n"},
		{name: "missing", want: ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			xcconfig := filepath.Join(t.TempDir(), "build.xcconfig")
			t.Setenv("XCODE_XCCONFIG_FILE", xcconfig)

			if test.contents != "" {
				if err := os.WriteFile(xcconfig, []byte(test.contents), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			for range 2 {
				script, err := setupXcode("/tmp/llvm.sock")
				if err != nil {
					t.Fatal(err)
				}

				if script != "" {
					t.Fatalf("got %q, want no shell code", script)
				}
			}

			got, err := os.ReadFile(xcconfig)
			if err != nil {
				t.Fatal(err)
			}

			include := "#include? \"" + filepath.Join(home, ".build-cache", "xcode.xcconfig") + "\"\n"

			if string(got) != test.want+include {
				t.Fatalf("got\n%s\nwant\n%s", got, test.want+include)
			}
		})
	}
}
