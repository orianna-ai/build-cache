package memory

import (
	"context"
	"errors"
	"io"
	"strings"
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

// TestPutKeepsExistingEntries checks that putting a key that already has an entry keeps it, since
// entries are immutable.
func TestPutKeepsExistingEntries(t *testing.T) {
	ctx := context.Background()
	s := NewStore(Config{Entries: map[string][]byte{"key": []byte("hello")}})

	if err := s.Put(ctx, "key", strings.NewReader("goodbye"), 7); err != nil {
		t.Fatal(err)
	}

	body, _, err := s.Get(ctx, "key")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()

	if data, _ := io.ReadAll(body); string(data) != "hello" {
		t.Fatalf("got %q, want the entry kept", data)
	}
}
