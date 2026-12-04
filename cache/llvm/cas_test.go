package llvm

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zeebo/blake3"

	casv1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/cas/v1"
	"github.com/orianna-ai/build-cache/store"
	"github.com/orianna-ai/build-cache/store/memory"
)

func newCAS(t *testing.T) *casService {
	return &casService{
		Cache: &Cache{
			Logger:  slog.New(slog.DiscardHandler),
			Store:   memory.NewStore(memory.Config{}),
			TempDir: t.TempDir(),
		},
	}
}

func inline(data string) *casv1.CASBytes {
	return &casv1.CASBytes{Contents: &casv1.CASBytes_Data{Data: []byte(data)}}
}

// contents reads the data in a blob, whether it was sent inline or as a file.
func contents(t *testing.T, blob *casv1.CASBytes) string {
	if path := blob.GetFilePath(); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		return string(data)
	}

	return string(blob.GetData())
}

// TestParseId checks both of the forms clients send ids in, and that anything else is rejected.
func TestParseId(t *testing.T) {
	hash := bytes.Repeat([]byte{0xab}, hashSize)

	tests := []struct {
		name  string
		value []byte
		want  bool
	}{
		{name: "raw", value: hash, want: true},
		{name: "string", value: []byte("llvmcas://" + hex.EncodeToString(hash)), want: true},
		{name: "hex", value: []byte(hex.EncodeToString(hash)), want: true},
		{name: "short", value: []byte("llvmcas://abab"), want: false},
		{name: "not hex", value: []byte("llvmcas://" + strings.Repeat("z", 64)), want: false},
		{name: "empty", value: nil, want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			id, err := parseId(test.value)

			if test.want && err != nil {
				t.Fatalf("got %v, want %x", err, hash)
			}

			if test.want && !bytes.Equal(id[:], hash) {
				t.Fatalf("got %x, want %x", id, hash)
			}

			if !test.want && err == nil {
				t.Fatalf("got %x, want an error", id)
			}
		})
	}
}

// TestCASId checks that an object's id is the hash LLVM gives it: BLAKE3 over the number of
// references, the references, the size of the data and the data, with the numbers as
// little-endian `uint64`s.
func TestCASId(t *testing.T) {
	cas := newCAS(t)

	saved, err := cas.Save(context.Background(), &casv1.CASSaveRequest{
		Data: &casv1.CASBlob{Blob: inline("child")},
	})
	if err != nil {
		t.Fatal(err)
	}

	child := saved.GetCasId().GetId()

	put, err := cas.Put(context.Background(), &casv1.CASPutRequest{
		Data: &casv1.CASObject{
			Blob:       inline("parent"),
			References: []*casv1.CASDataID{{Id: child}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	childHash := blake3.Sum256([]byte("\x00\x00\x00\x00\x00\x00\x00\x00\x05\x00\x00\x00\x00\x00\x00\x00child"))

	preimage := binary.LittleEndian.AppendUint64(nil, 1)
	preimage = append(preimage, childHash[:]...)
	preimage = binary.LittleEndian.AppendUint64(preimage, 6)
	preimage = append(preimage, "parent"...)
	parentHash := blake3.Sum256(preimage)

	if got, want := string(child), "llvmcas://"+hex.EncodeToString(childHash[:]); got != want {
		t.Fatalf("got child %s, want %s", got, want)
	}

	if got, want := string(put.GetCasId().GetId()), "llvmcas://"+hex.EncodeToString(parentHash[:]); got != want {
		t.Fatalf("got parent %s, want %s", got, want)
	}
}

// TestCASRoundTrip checks that objects read back the way they were written, whether Xcode sends
// and asks for their data inline or in files.
func TestCASRoundTrip(t *testing.T) {
	tests := []struct {
		name       string
		fromDisk   bool
		toDisk     bool
		data       string
		references int
	}{
		{name: "inline", data: "hello"},
		{name: "empty", data: ""},
		{name: "from disk", fromDisk: true, data: "hello"},
		{name: "to disk", toDisk: true, data: "hello"},
		{name: "references", data: "hello", references: 3},
		{name: "large", fromDisk: true, toDisk: true, data: strings.Repeat("x", 1<<20), references: 2},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			cas := newCAS(t)

			references := []*casv1.CASDataID{}
			for i := range test.references {
				saved, err := cas.Save(ctx, &casv1.CASSaveRequest{
					Data: &casv1.CASBlob{Blob: inline(strings.Repeat("r", i))},
				})
				if err != nil {
					t.Fatal(err)
				}

				references = append(references, saved.GetCasId())
			}

			blob := inline(test.data)
			if test.fromDisk {
				path := filepath.Join(t.TempDir(), "blob")
				if err := os.WriteFile(path, []byte(test.data), 0o600); err != nil {
					t.Fatal(err)
				}

				blob = &casv1.CASBytes{Contents: &casv1.CASBytes_FilePath{FilePath: path}}
			}

			put, err := cas.Put(ctx, &casv1.CASPutRequest{
				Data: &casv1.CASObject{Blob: blob, References: references},
			})
			if err != nil {
				t.Fatal(err)
			}

			if put.GetError() != nil {
				t.Fatalf("got error %q from put", put.GetError().GetDescription())
			}

			got, err := cas.Get(ctx, &casv1.CASGetRequest{CasId: put.GetCasId(), WriteToDisk: test.toDisk})
			if err != nil {
				t.Fatal(err)
			}

			if got.GetOutcome() != casv1.CASGetResponse_SUCCESS {
				t.Fatalf("got outcome %s from get, want SUCCESS: %s", got.GetOutcome(), got.GetError())
			}

			if test.toDisk != (got.GetData().GetBlob().GetFilePath() != "") {
				t.Fatalf("got blob %v, want it on disk %t", got.GetData().GetBlob(), test.toDisk)
			}

			if data := contents(t, got.GetData().GetBlob()); data != test.data {
				t.Fatalf("got %d bytes of data, want %d", len(data), len(test.data))
			}

			if len(got.GetData().GetReferences()) != len(references) {
				t.Fatalf("got %d references, want %d", len(got.GetData().GetReferences()), len(references))
			}

			for i, reference := range got.GetData().GetReferences() {
				if !bytes.Equal(reference.GetId(), references[i].GetId()) {
					t.Fatalf("got reference %s, want %s", reference.GetId(), references[i].GetId())
				}
			}

			loaded, err := cas.Load(ctx, &casv1.CASLoadRequest{CasId: put.GetCasId(), WriteToDisk: test.toDisk})
			if err != nil {
				t.Fatal(err)
			}

			if loaded.GetOutcome() != casv1.CASLoadResponse_SUCCESS {
				t.Fatalf("got outcome %s from load, want SUCCESS: %s", loaded.GetOutcome(), loaded.GetError())
			}

			if data := contents(t, loaded.GetData().GetBlob()); data != test.data {
				t.Fatalf("got %d bytes of data, want %d", len(data), len(test.data))
			}
		})
	}
}

// TestCASTempDir checks that an object Xcode asks for on disk is written to the temporary directory,
// which is created if it doesn't exist, since it can be removed while the cache is serving.
func TestCASTempDir(t *testing.T) {
	ctx := context.Background()
	cas := newCAS(t)
	cas.TempDir = filepath.Join(cas.TempDir, "missing")

	put, err := cas.Put(ctx, &casv1.CASPutRequest{Data: &casv1.CASObject{Blob: inline("hello")}})
	if err != nil {
		t.Fatal(err)
	}

	got, err := cas.Get(ctx, &casv1.CASGetRequest{CasId: put.GetCasId(), WriteToDisk: true})
	if err != nil {
		t.Fatal(err)
	}

	if path := got.GetData().GetBlob().GetFilePath(); filepath.Dir(path) != cas.TempDir {
		t.Fatalf("got %q, want a file in %q", path, cas.TempDir)
	}

	if data := contents(t, got.GetData().GetBlob()); data != "hello" {
		t.Fatalf("got %q, want %q", data, "hello")
	}
}

// TestRemoveAbandonedObjects checks that objects older than an hour are removed, and newer ones,
// which a request could still be using, are kept.
func TestRemoveAbandonedObjects(t *testing.T) {
	cas := newCAS(t)

	for _, name := range []string{"object-old", "object-new"} {
		if err := os.WriteFile(filepath.Join(cas.TempDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(cas.TempDir, "object-old"), old, old); err != nil {
		t.Fatal(err)
	}

	cas.removeAbandonedObjects()

	if _, err := os.Stat(filepath.Join(cas.TempDir, "object-old")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("got %v, want object-old removed", err)
	}

	if _, err := os.Stat(filepath.Join(cas.TempDir, "object-new")); err != nil {
		t.Fatalf("got %v, want object-new kept", err)
	}
}

// TestCASMissing checks that an object that was never stored is a miss rather than an error.
func TestCASMissing(t *testing.T) {
	ctx := context.Background()
	cas := newCAS(t)
	id := &casv1.CASDataID{Id: bytes.Repeat([]byte{1}, hashSize)}

	got, err := cas.Get(ctx, &casv1.CASGetRequest{CasId: id})
	if err != nil {
		t.Fatal(err)
	}

	if got.GetOutcome() != casv1.CASGetResponse_OBJECT_NOT_FOUND {
		t.Fatalf("got outcome %s from get, want OBJECT_NOT_FOUND", got.GetOutcome())
	}

	loaded, err := cas.Load(ctx, &casv1.CASLoadRequest{CasId: id})
	if err != nil {
		t.Fatal(err)
	}

	if loaded.GetOutcome() != casv1.CASLoadResponse_OBJECT_NOT_FOUND {
		t.Fatalf("got outcome %s from load, want OBJECT_NOT_FOUND", loaded.GetOutcome())
	}
}

// TestCASCorrupt checks that an object whose stored bytes don't hash to its id is an error, that
// it's deleted, so it can be stored again, and that no file is left behind for it.
func TestCASCorrupt(t *testing.T) {
	tests := []struct {
		name    string
		corrupt func([]byte) []byte
	}{
		{name: "flipped", corrupt: func(b []byte) []byte { b[len(b)-1] ^= 1; return b }},
		{name: "truncated", corrupt: func(b []byte) []byte { return b[:len(b)-1] }},
		{name: "empty", corrupt: func(b []byte) []byte { return nil }},
		{name: "references", corrupt: func(b []byte) []byte { b[7] = 0xff; return b }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			cas := newCAS(t)

			saved, err := cas.Save(ctx, &casv1.CASSaveRequest{Data: &casv1.CASBlob{Blob: inline("hello")}})
			if err != nil {
				t.Fatal(err)
			}

			id, err := parseId(saved.GetCasId().GetId())
			if err != nil {
				t.Fatal(err)
			}

			reader, _, err := cas.Store.Get(ctx, objectKey(id))
			if err != nil {
				t.Fatal(err)
			}

			stored, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}

			corrupted := test.corrupt(stored)
			if err := cas.Store.Put(ctx, objectKey(id), bytes.NewReader(corrupted), int64(len(corrupted))); err != nil {
				t.Fatal(err)
			}

			got, err := cas.Load(ctx, &casv1.CASLoadRequest{CasId: saved.GetCasId(), WriteToDisk: true})
			if err != nil {
				t.Fatal(err)
			}

			if got.GetOutcome() != casv1.CASLoadResponse_ERROR {
				t.Fatalf("got outcome %s, want ERROR", got.GetOutcome())
			}

			if files, _ := os.ReadDir(cas.TempDir); len(files) != 0 {
				t.Fatalf("got %d files left behind, want 0", len(files))
			}

			if _, err := cas.Store.Stat(ctx, objectKey(id)); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("got %v, want the corrupt object deleted", err)
			}
		})
	}
}
