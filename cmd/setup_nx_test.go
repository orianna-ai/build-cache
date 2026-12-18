package cmd

import (
	"maps"
	"os/exec"
	"testing"
)

// TestSetupNx runs the printed shell code and checks that Nx's self-hosted remote cache is exported
// as the HTTP cache's `/nx` path, that Nx Cloud is turned off so Nx uses it, and that a variable
// that's already set is left as it is.
func TestSetupNx(t *testing.T) {
	variables, err := setupNx("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	script := shellCode(variables)

	script = "set -eu\n" + script + `printf '%s %s' "$NX_SELF_HOSTED_REMOTE_CACHE_SERVER" "$NX_NO_CLOUD"`

	for _, test := range []struct {
		name string
		env  []string
		want string
	}{
		{name: "unset", env: []string{}, want: "http://127.0.0.1:12321/nx true"},
		{
			name: "already set",
			env:  []string{"NX_SELF_HOSTED_REMOTE_CACHE_SERVER=http://custom", "NX_NO_CLOUD=false"},
			want: "http://custom false",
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

// TestSetupNxJSON checks that json has Nx's self-hosted remote cache and Nx Cloud turned off, and leaves out a variable that's already set.
func TestSetupNxJSON(t *testing.T) {
	variables, err := setupNx("127.0.0.1:12321")
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name string
		env  map[string]string
		want map[string]string
	}{
		{
			name: "unset",
			want: map[string]string{"NX_SELF_HOSTED_REMOTE_CACHE_SERVER": "http://127.0.0.1:12321/nx", "NX_NO_CLOUD": "true"},
		},
		{
			name: "already set",
			env:  map[string]string{"NX_SELF_HOSTED_REMOTE_CACHE_SERVER": "http://custom", "NX_NO_CLOUD": "false"},
			want: map[string]string{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := resolveWith(t, variables, test.env); !maps.Equal(got, test.want) {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}
