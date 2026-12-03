package cmd

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"
)

// TestReady checks that ready fails with nothing listening, even after waiting until its deadline, and
// that it returns once something starts listening before its deadline.
func TestReady(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "llvm.sock")
	ctx := context.Background()

	if err := ready(ctx, "unix", socket, time.Now()); err == nil {
		t.Fatal("got nil, want an error with nothing listening")
	}

	if err := ready(ctx, "unix", socket, time.Now().Add(200*time.Millisecond)); err == nil {
		t.Fatal("got nil, want an error with nothing listening within the timeout")
	}

	go func() {
		time.Sleep(200 * time.Millisecond)

		listener, err := net.Listen("unix", socket)
		if err != nil {
			return
		}

		t.Cleanup(func() { listener.Close() })
	}()

	if err := ready(ctx, "unix", socket, time.Now().Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}

	if err := ready(ctx, "unix", socket, time.Now()); err != nil {
		t.Fatal(err)
	}
}
