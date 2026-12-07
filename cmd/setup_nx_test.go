package cmd

import "testing"

// TestSetupNx checks that Nx's self-hosted remote cache is exported as the HTTP cache's `/nx` path.
func TestSetupNx(t *testing.T) {
	script, err := setupNx("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	if want := "\n[ -n \"${NX_SELF_HOSTED_REMOTE_CACHE_SERVER:-}\" ] || export NX_SELF_HOSTED_REMOTE_CACHE_SERVER='http://127.0.0.1:12321/nx'\n"; script != want {
		t.Fatalf("got %q, want %q", script, want)
	}
}
