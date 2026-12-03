package cmd

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"
)

// TestReady checks that ready fails at once with nothing listening, and that with a timeout it
// returns once a server starts listening.
func TestReady(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "llvm.sock")
	addresses := [][2]string{{"unix", socket}}

	if err := ready(context.Background(), 0, addresses); err == nil {
		t.Fatal("got nil, want an error with nothing listening")
	}

	if err := ready(context.Background(), 200*time.Millisecond, addresses); err == nil {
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

	if err := ready(context.Background(), 5*time.Second, addresses); err != nil {
		t.Fatal(err)
	}

	if err := ready(context.Background(), 0, addresses); err != nil {
		t.Fatal(err)
	}
}
