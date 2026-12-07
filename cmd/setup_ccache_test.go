package cmd

import "testing"

// TestSetupCcache checks that ccache's remote storage is exported as the HTTP cache's `/ccache`
// path, and that CMake's compiler launchers are exported as ccache where it's installed.
func TestSetupCcache(t *testing.T) {
	script, err := setupCcache("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	want := "[ -n \"${CCACHE_REMOTE_STORAGE:-}\" ] || export CCACHE_REMOTE_STORAGE='http://127.0.0.1:12321/ccache'\n" +
		"! command -v ccache >/dev/null 2>&1 || [ -n \"${CMAKE_C_COMPILER_LAUNCHER:-}\" ] || export CMAKE_C_COMPILER_LAUNCHER='ccache'\n" +
		"! command -v ccache >/dev/null 2>&1 || [ -n \"${CMAKE_CXX_COMPILER_LAUNCHER:-}\" ] || export CMAKE_CXX_COMPILER_LAUNCHER='ccache'\n"

	if script != want {
		t.Fatalf("got %q, want %q", script, want)
	}
}
