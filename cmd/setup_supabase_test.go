package cmd

import (
	"os/exec"
	"testing"
)

// TestSetupSupabase runs the printed shell code and checks that the Supabase CLI's image registry
// is exported as the registry cache's mirror of public.ecr.aws, unless it's already set.
func TestSetupSupabase(t *testing.T) {
	script, err := setupSupabase("127.0.0.1:12323")
	if err != nil {
		t.Fatal(err)
	}

	script = "set -eu\n" + script + `printf '%s' "$SUPABASE_INTERNAL_IMAGE_REGISTRY"`

	for _, test := range []struct {
		name string
		env  []string
		want string
	}{
		{name: "unset", env: []string{}, want: "127.0.0.1:12323/public.ecr.aws"},
		{name: "already set", env: []string{"SUPABASE_INTERNAL_IMAGE_REGISTRY=docker.io"}, want: "docker.io"},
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
