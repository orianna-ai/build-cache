package cmd

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/orianna-ai/build-cache/cache"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestMain runs the test binary as client go, connected to the socket in `GOCACHE_TEST_SOCKET`,
// when TestSetupGoConnects's go command runs it as its GOCACHEPROG.
func TestMain(m *testing.M) {
	if socket := os.Getenv("GOCACHE_TEST_SOCKET"); socket != "" {
		if err := clientGo(socket, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}

		os.Exit(0)
	}

	os.Exit(m.Run())
}

// TestSetupGo checks that GOCACHEPROG is exported as client go, quoted the way the go command splits
// it, that one that's already set is left as it is, and that the code runs under `set -eu`.
func TestSetupGo(t *testing.T) {
	for _, test := range []struct {
		name       string
		executable string
		env        []string
		want       string
	}{
		{
			name:       "unset",
			executable: "/usr/local/bin/build-cache",
			want:       "'/usr/local/bin/build-cache' client go",
		},
		{
			name:       "quote in path",
			executable: "/home/it's me/bin/build-cache",
			want:       `"/home/it's me/bin/build-cache" client go`,
		},
		{
			name:       "already set",
			executable: "/usr/local/bin/build-cache",
			env:        []string{"GOCACHEPROG=/custom"},
			want:       "/custom",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			variables, err := setupGo(test.executable)
			if err != nil {
				t.Fatal(err)
			}

			script := shellCode(variables)

			command := exec.Command("/bin/sh", "-c", "set -eu\n"+script+`printf '%s' "$GOCACHEPROG"`)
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

	if _, err := setupGo(`/it's "odd"/build-cache`); err == nil {
		t.Fatal("got no error for a path with both kinds of quote")
	}
}

// TestSetupGoConnects builds a program through the GOCACHEPROG that setup go exports, with
// build-cache at a path that has characters the go command splits on.
func TestSetupGoConnects(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the standard library")
	}

	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go isn't installed")
	}

	ctx, cancel := context.WithCancel(context.Background())
	socket := filepath.Join(t.TempDir(), "go.sock")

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

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	executable := filepath.Join(t.TempDir(), "it's me", "build-cache")

	if err := os.MkdirAll(filepath.Dir(executable), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(self, executable); err != nil {
		t.Fatal(err)
	}

	variables, err := setupGo(executable)
	if err != nil {
		t.Fatal(err)
	}

	script := shellCode(variables)

	module := t.TempDir()

	for name, contents := range map[string]string{
		"go.mod":  "module example\n\ngo 1.24\n",
		"main.go": "package main\n\nfunc main() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(module, name), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	command := exec.Command("/bin/sh", "-c", "set -eu\n"+script+`exec go build -o "$OUT" .`)
	command.Dir = module
	command.Env = append(
		os.Environ(),
		"GOCACHE="+t.TempDir(),
		"GOCACHEPROG=",
		"GOFLAGS=",
		"GOTOOLCHAIN=local",
		"GOCACHE_TEST_SOCKET="+socket,
		"OUT="+filepath.Join(t.TempDir(), "example"),
	)

	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

// TestClientGo checks that client go fails when the go cache isn't being served, so the go command
// reports it.
func TestClientGo(t *testing.T) {
	if err := clientGo(filepath.Join(t.TempDir(), "go.sock"), nil, nil); err == nil {
		t.Fatal("got no error with no go cache")
	}
}

// TestSetupGoJSON checks that json has GOCACHEPROG as client go, quoted the way the go command splits it, and leaves out a variable that's already set.
func TestSetupGoJSON(t *testing.T) {
	variables, err := setupGo("/usr/local/bin/build-cache")
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name string
		env  map[string]string
		want map[string]string
	}{
		{name: "unset", want: map[string]string{"GOCACHEPROG": "'/usr/local/bin/build-cache' client go"}},
		{name: "already set", env: map[string]string{"GOCACHEPROG": "/custom"}, want: map[string]string{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := resolveWith(t, variables, test.env); !maps.Equal(got, test.want) {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}
