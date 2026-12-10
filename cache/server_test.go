package cache

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/orianna-ai/build-cache/store/memory"
)

// TestServer checks that a server replaces a socket left behind by a previous run, and that it
// serves its store over HTTP until it's stopped. It listens before it serves, so a request needn't
// wait for it to start.
func TestServer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	socket := filepath.Join(t.TempDir(), "llvm", "llvm.sock")

	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(socket, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	config := Config{
		BazelAddress: "127.0.0.1:0",
		GoDir:        filepath.Join(t.TempDir(), "go"),
		GoSocket:     filepath.Join(filepath.Dir(socket), "go.sock"),
		HTTPAddress:  "127.0.0.1:0",
		LLVMSocket:   socket,
	}

	store := memory.NewStore(memory.Config{
		Entries: map[string][]byte{"http/key": []byte("hello")},
	})

	server, err := NewServer(config, store)
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error)
	go func() {
		done <- server.Serve(ctx)
	}()

	response, err := http.Get("http://" + server.httpListener.Addr().String() + "/key")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	if string(body) != "hello" {
		t.Fatalf("got %q, want %q", body, "hello")
	}

	if info, err := os.Stat(socket); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("got %v (%v), want a socket at %s", info, err, socket)
	}

	cancel()

	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
