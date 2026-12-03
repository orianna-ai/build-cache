package cmd

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"
)

// TestWait checks that wait returns once a server starts listening, and fails if none does.
func TestWait(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "llvm.sock")
	addresses := [][2]string{{"unix", socket}}

	if err := wait(context.Background(), 200*time.Millisecond, addresses); err == nil {
		t.Fatal("got nil, want an error with nothing listening")
	}

	go func() {
		time.Sleep(200 * time.Millisecond)

		listener, err := net.Listen("unix", socket)
		if err != nil {
			return
		}

		t.Cleanup(func() { listener.Close() })
	}()

	if err := wait(context.Background(), 5*time.Second, addresses); err != nil {
		t.Fatal(err)
	}
}
