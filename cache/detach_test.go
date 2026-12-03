package cache

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orianna-ai/build-cache/store/memory"
)

// testServerVariable names the environment variable that makes this test binary serve a memory
// store on the address it holds, or exit at once if it holds "fail", instead of running tests.
const testServerVariable = "BUILD_CACHE_TEST_SERVER"

func TestMain(m *testing.M) {
	address, ok := os.LookupEnv(testServerVariable)
	if !ok {
		os.Exit(m.Run())
	}

	if address == "fail" {
		os.Exit(1)
	}

	server, err := NewServer(Config{HTTPAddress: address}, memory.NewStore(memory.Config{}))
	if err != nil {
		os.Exit(1)
	}

	// A detached server outlives the test that started it, so it stops itself.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	_ = server.Serve(ctx)
}

// TestDetach checks that a detached server is listening once `Detach` returns.
func TestDetach(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	address := listener.Addr().String()
	listener.Close()

	t.Setenv(testServerVariable, address)

	if err := Detach(context.Background(), []string{"-test.run=^$"}, filepath.Join(t.TempDir(), "serve.log")); err != nil {
		t.Fatal(err)
	}

	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatalf("got %v, want the server listening once Detach returned", err)
	}

	conn.Close()
}

// TestDetachFailsIfTheServerStops checks that `Detach` fails at once if the server stops before it
// listens.
func TestDetachFailsIfTheServerStops(t *testing.T) {
	t.Setenv(testServerVariable, "fail")

	log := filepath.Join(t.TempDir(), "serve.log")
	start := time.Now()

	err := Detach(context.Background(), []string{"-test.run=^$"}, log)
	if err == nil || !strings.Contains(err.Error(), log) {
		t.Fatalf("got %v, want an error that points at %s", err, log)
	}

	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("took %s to fail, want it to fail at once", elapsed)
	}
}
