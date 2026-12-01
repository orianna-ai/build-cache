package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSetupXcode checks that the xcconfig lands in `~/.build-cache`, turns on the compilation
// cache, and points it at the LLVM socket.
func TestSetupXcode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	script, err := setupXcode("/tmp/llvm.sock")
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(home, ".build-cache", "xcode.xcconfig")

	if want := "[ -n \"${XCODE_XCCONFIG_FILE:-}\" ] || export XCODE_XCCONFIG_FILE='" + path + "'\n"; script != want {
		t.Fatalf("got %q, want %q", script, want)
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
