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

		for _, address := range [][2]string{{"tcp", httpAddress}, {"unix", llvmSocket}} {
			listener, err := net.Listen(address[0], address[1])
			if err != nil {
				return
			}

			t.Cleanup(func() { listener.Close() })
		}
	}()

	if err := run(true, 5*time.Second); err != nil {
		t.Fatal(err)
	}

	if err := run(false, 0); err != nil {
		t.Fatal(err)
	}
}
