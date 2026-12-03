package cmd

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestServerArgs checks that a detached server's supervisor and server run without --detach, and
// the server without --supervise, whichever way the flags are spelled.
func TestServerArgs(t *testing.T) {
	args := []string{"serve", "s3", "--detach", "--bucket", "b", "--detach=true", "--supervise", "--log", "l"}
	want := []string{"serve", "s3", "--bucket", "b", "--log", "l"}

	if got := serverArgs(args); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestDetach checks that a detached server is reachable once serve returns, and that it serves
// again after it's killed.
func TestDetach(t *testing.T) {
	if _, err := exec.LookPath("pkill"); err != nil {
		t.Skip("pkill isn't installed")
	}

	dir := t.TempDir()
	binary := filepath.Join(dir, "build-cache")

	if output, err := exec.Command("go", "build", "-o", binary, "..").CombinedOutput(); err != nil {
		t.Fatalf("couldn't build build-cache: %v\n%s", err, output)
	}

	home := filepath.Join(dir, "home")
	env := append(os.Environ(), "HOME="+home)

	stop := func(pattern string) {
		kill := exec.Command("pkill", "-KILL", "-xf", pattern)
		kill.Env = env
		_ = kill.Run()
	}

	t.Cleanup(func() {
		stop(binary + " serve memory --supervise")
		stop(binary + " serve memory")
	})

	serve := exec.Command(binary, "serve", "memory", "--detach")
	serve.Env = env

	if output, err := serve.CombinedOutput(); err != nil {
		t.Fatalf("serve --detach failed: %v\n%s", err, output)
	}

	if !dialable() {
		t.Fatal("got nothing serving once serve --detach returned")
	}

	stop(binary + " serve memory")

	deadline := time.Now().Add(10 * time.Second)
	for {
		log, _ := os.ReadFile(filepath.Join(home, ".build-cache", "serve.log"))
		if strings.Contains(string(log), "restarting it") && dialable() {
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf("got no server again after it was killed; log:\n%s", log)
		}

		time.Sleep(100 * time.Millisecond)
	}
}

func dialable() bool {
	conn, err := net.DialTimeout("tcp", httpAddress, time.Second)
	if err != nil {
		return false
	}

	conn.Close()

	return true
}
