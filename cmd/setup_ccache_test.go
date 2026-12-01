package cmd

import "testing"

// TestSetupCcache checks that ccache's remote storage is exported as the HTTP cache's `/ccache`
// path.
func TestSetupCcache(t *testing.T) {
	script, err := setupCcache("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	if want := "[ -n \"${CCACHE_REMOTE_STORAGE:-}\" ] || export CCACHE_REMOTE_STORAGE='http://127.0.0.1:12321/ccache'\n"; script != want {
		t.Fatalf("got %q, want %q", script, want)
	}
}
