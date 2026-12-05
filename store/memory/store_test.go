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

// TestCreateKeepsExistingEntries checks that creating a key keeps an entry already there, stores a
// missing one, and that putting a key replaces its entry.
func TestCreateKeepsExistingEntries(t *testing.T) {
	ctx := context.Background()
	s := NewStore(Config{Entries: map[string][]byte{"key": []byte("saved")}})

	if err := s.Create(ctx, "key", strings.NewReader("new"), 3); err != nil {
		t.Fatal(err)
	}

	if err := s.Create(ctx, "other", strings.NewReader("new"), 3); err != nil {
		t.Fatal(err)
	}

	for key, want := range map[string]string{"key": "saved", "other": "new"} {
		if got := s.entries[key]; string(got) != want {
			t.Fatalf("got %q at %q, want %q", got, key, want)
		}
	}

	if err := s.Put(ctx, "key", strings.NewReader("new"), 3); err != nil {
		t.Fatal(err)
	}

	if got := s.entries["key"]; string(got) != "new" {
		t.Fatalf("got %q, want the entry replaced", got)
	}
}
