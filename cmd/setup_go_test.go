package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSetupGo checks that GOCACHEPROG is exported, quoted the way the go command splits it, only
// where socat is on `PATH`, that a GOCACHEPROG that's already set is left as it is, and that a
// shell that exits on the first failure runs the code either way.
func TestSetupGo(t *testing.T) {
	bin := t.TempDir()

	if err := os.WriteFile(filepath.Join(bin, "socat"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name   string
		socket string
		env    []string
		want   string
	}{
		{
			name:   "installed",
			socket: "/home/me/.build-cache/go.sock",
			env:    []string{"PATH=" + bin},
			want:   "socat - 'UNIX-CONNECT:/home/me/.build-cache/go.sock'",
		},
		{
			name:   "quote in path",
			socket: "/home/it's me/.build-cache/go.sock",
			env:    []string{"PATH=" + bin},
			want:   `socat - "UNIX-CONNECT:/home/it's me/.build-cache/go.sock"`,
		},
		{
			name:   "not installed",
			socket: "/home/me/.build-cache/go.sock",
			env:    []string{"PATH=" + t.TempDir()},
			want:   "",
		},
		{
			name:   "already set",
			socket: "/home/me/.build-cache/go.sock",
			env:    []string{"PATH=" + bin, "GOCACHEPROG=/custom"},
			want:   "/custom",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			script, err := setupGo(test.socket)
			if err != nil {
				t.Fatal(err)
			}

			command := exec.Command("/bin/sh", "-c", "set -eu\n"+script+`printf '%s' "${GOCACHEPROG:-}"`)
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

	if _, err := setupGo(`/it's "odd"/go.sock`); err == nil {
		t.Fatal("got no error for a path with both kinds of quote")
	}
}
