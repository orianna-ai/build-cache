package cmd

import "testing"

// TestSetupCcache checks that ccache's remote storage is the HTTP cache's `/ccache` path.
func TestSetupCcache(t *testing.T) {
	if got, want := setupCcache("127.0.0.1:12321"), "http://127.0.0.1:12321/ccache"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
