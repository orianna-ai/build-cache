package memory

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/orianna-ai/build-cache/store"
)

// TestNewStore checks that a store starts with the entries it's configured with, and that it has
// its own copy of them.
func TestNewStore(t *testing.T) {
	ctx := context.Background()
	entry := []byte("hello")

	s := NewStore(Config{
		Entries: map[string][]byte{"key": entry},
	})

	entry[0] = 'j'

	body, size, err := s.Get(ctx, "key")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()

	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}

	if string(data) != "hello" || size != 5 {
		t.Fatalf("got %q (%d bytes), want %q", data, size, "hello")
	}

	if _, _, err := s.Get(ctx, "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got %v, want store.ErrNotFound", err)
	}
}
