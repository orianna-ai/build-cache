package cmd

import "testing"

// TestSetupTurbo checks that Turborepo's remote cache is exported as the HTTP cache's `/turbo`
// path, with the team and token Turborepo needs before it uses one.
func TestSetupTurbo(t *testing.T) {
	script, err := setupTurbo("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	want := `
[ -n "${TURBO_API:-}" ] || export TURBO_API='http://127.0.0.1:12321/turbo'
[ -n "${TURBO_TEAM:-}" ] || export TURBO_TEAM='build-cache'
[ -n "${TURBO_TOKEN:-}" ] || export TURBO_TOKEN='build-cache'
`

	if script != want {
		t.Fatalf("got\n%s\nwant\n%s", script, want)
	}
}
