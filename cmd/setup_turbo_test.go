package cmd

import (
	"os/exec"
	"testing"
)

// TestSetupTurbo runs the printed shell code and checks that Turborepo's remote cache is exported
// as the HTTP cache's `/turbo` path, with the team and token Turborepo needs before it uses one,
// and that a variable that's already set is left as it is.
func TestSetupTurbo(t *testing.T) {
	script, err := setupTurbo("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	script = "set -eu\n" + script + `printf '%s %s %s' "$TURBO_API" "$TURBO_TEAM" "$TURBO_TOKEN"`

	for _, test := range []struct {
		name string
		env  []string
		want string
	}{
		{name: "unset", env: []string{}, want: "http://127.0.0.1:12321/turbo build-cache build-cache"},
		{
			name: "already set",
			env:  []string{"TURBO_API=http://custom", "TURBO_TEAM=team"},
			want: "http://custom team build-cache",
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
