package cmd

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"
)

// TestReady checks that ready fails with nothing listening, even with --wait once its timeout
// passes, and that with --wait it returns once the server starts listening.
func TestReady(t *testing.T) {
	previous := llvmSocket
	llvmSocket = filepath.Join(t.TempDir(), "llvm.sock")
	t.Cleanup(func() { llvmSocket = previous })
	readyCmd.SetContext(context.Background())

	run := func(wait bool, timeout time.Duration) error {
		readyWait, readyTimeout = wait, timeout
		return readyCmd.RunE(readyCmd, nil)
	}

	if err := run(false, 0); err == nil {
		t.Fatal("got nil, want an error with nothing listening")
	}

	if err := run(true, 200*time.Millisecond); err == nil {
		t.Fatal("got nil, want an error with nothing listening within the timeout")
	}

	go func() {
		time.Sleep(200 * time.Millisecond)

		httpListener, err := net.Listen("tcp", httpAddress)
		if err != nil {
			return
		}

		llvmListener, err := net.Listen("unix", llvmSocket)
		if err != nil {
			httpListener.Close()
			return
		}

		t.Cleanup(func() {
			httpListener.Close()
			llvmListener.Close()
		})
	}()

	if err := run(true, 5*time.Second); err != nil {
		t.Fatal(err)
	}

	if err := run(false, 0); err != nil {
		t.Fatal(err)
	}
}
