package cmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/orianna-ai/build-cache/cache"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestSetupGo checks that GOCACHEPROG is exported, escaped for socat and quoted the way the go
// command splits it, only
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
			want:   `socat - "UNIX-CONNECT:/home/it\'s\ me/.build-cache/go.sock"`,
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

// TestSetupGoConnects checks that the go command reaches the go cache through the GOCACHEPROG that
// setup go exports, at a socket whose path has characters that both the go command and socat
// split on, by building a program with it.
func TestSetupGoConnects(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the standard library")
	}

	for _, tool := range []string{"go", "socat"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " isn't installed")
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	socket := filepath.Join(t.TempDir(), "a, b:c's (d)", "go.sock")

	server, err := cache.NewServer(cache.Config{GoDir: t.TempDir(), GoSocket: socket}, memory.NewStore(memory.Config{}))
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error)
	go func() {
		done <- server.Serve(ctx)
	}()

	t.Cleanup(func() {
		cancel()

		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	script, err := setupGo(socket)
	if err != nil {
		t.Fatal(err)
	}

	module := t.TempDir()

	for name, contents := range map[string]string{
		"go.mod":  "module example\n\ngo 1.24\n",
		"main.go": "package main\n\nfunc main() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(module, name), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	command := exec.Command("/bin/sh", "-c", "set -eu\n"+script+`[ -n "$GOCACHEPROG" ]; exec go build -o "$OUT" .`)
	command.Dir = module
	command.Env = append(os.Environ(), "GOCACHE="+t.TempDir(), "GOCACHEPROG=", "GOFLAGS=", "GOTOOLCHAIN=local", "OUT="+filepath.Join(t.TempDir(), "example"))

	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}
