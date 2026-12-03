package llvm

import (
	"context"
	"log/slog"
	"testing"

	keyvaluev1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/keyvalue/v1"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestKeyValue checks that a key misses until a value is put, and then reads back that value.
func TestKeyValue(t *testing.T) {
	ctx := context.Background()

	keyValue := &keyValueService{
		Cache: &Cache{
			Logger: slog.New(slog.DiscardHandler),
			Store:  memory.NewStore(memory.Config{}),
		},
	}

	got, err := keyValue.GetValue(ctx, &keyvaluev1.GetValueRequest{Key: []byte("key")})
	if err != nil {
		t.Fatal(err)
	}

	if got.GetOutcome() != keyvaluev1.GetValueResponse_KEY_NOT_FOUND {
		t.Fatalf("got outcome %s, want KEY_NOT_FOUND", got.GetOutcome())
	}

	put, err := keyValue.PutValue(ctx, &keyvaluev1.PutValueRequest{
		Key:   []byte("key"),
		Value: &keyvaluev1.Value{Entries: map[string][]byte{"output": []byte("llvmcas://ab")}},
	})
	if err != nil {
		t.Fatal(err)
	}

	if put.GetError() != nil {
		t.Fatalf("got error %q from put", put.GetError().GetDescription())
	}

	got, err = keyValue.GetValue(ctx, &keyvaluev1.GetValueRequest{Key: []byte("key")})
	if err != nil {
		t.Fatal(err)
	}

	if got.GetOutcome() != keyvaluev1.GetValueResponse_SUCCESS {
		t.Fatalf("got outcome %s, want SUCCESS", got.GetOutcome())
	}

	if entry := string(got.GetValue().GetEntries()["output"]); entry != "llvmcas://ab" {
		t.Fatalf("got entry %q, want %q", entry, "llvmcas://ab")
	}
}
