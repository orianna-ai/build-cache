package memory

import (
	"context"
	"errors"
	"io"
	"slices"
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

// TestPutKeepsExistingEntries checks that Put skips keys that exist and stores ones that don't.
func TestPutKeepsExistingEntries(t *testing.T) {
	ctx := context.Background()
	s := NewStore(Config{Entries: map[string][]byte{"key": []byte("saved")}})

	if err := s.Put(ctx, "key", strings.NewReader("new"), 3); err != nil {
		t.Fatal(err)
	}

	if err := s.Put(ctx, "other", strings.NewReader("new"), 3); err != nil {
		t.Fatal(err)
	}

	for key, want := range map[string]string{"key": "saved", "other": "new"} {
		if got := s.entries[key]; string(got) != want {
			t.Fatalf("got %q at %q, want %q", got, key, want)
		}
	}
}

// TestList checks that List yields only the keys under its prefix, in order, and stops when the
// caller does.
func TestList(t *testing.T) {
	ctx := context.Background()
	s := NewStore(Config{Entries: map[string][]byte{
		"run/b":   nil,
		"run/a":   nil,
		"runner":  nil,
		"http/ab": nil,
	}})

	var keys []string
	for key, err := range s.List(ctx, "run/") {
		if err != nil {
			t.Fatal(err)
		}

		keys = append(keys, key)
	}

	if !slices.Equal(keys, []string{"run/a", "run/b"}) {
		t.Fatalf("got %q, want [run/a run/b]", keys)
	}

	for key, err := range s.List(ctx, "") {
		if err != nil {
			t.Fatal(err)
		}

		if key != "http/ab" {
			t.Fatalf("got %q first, want http/ab", key)
		}

		break
	}
}
