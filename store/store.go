package store

import (
	"context"
	"errors"
	"io"
	"iter"
	"time"
)

// ErrNotFound is returned when a key has no entry. It's a cache miss, not a failure, so callers
// must keep it apart from every other error: a miss means the build does the work itself, but an
// error means the store couldn't be reached.
var ErrNotFound = errors.New("not found")

// Store is a flat namespace of immutable entries. Entries are streamed in and out rather than held
// in memory, because a single entry can be a large object file or archive.
type Store interface {
	// Delete removes the entry at `key`. Deleting a key with no entry is not an error.
	Delete(ctx context.Context, key string) error

	// Get opens the entry at `key` and returns it with its size in bytes. The caller must close
	// it. It returns `ErrNotFound` if there's no entry.
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)

	// List yields the entries whose keys start with `prefix`, in no particular order. If listing
	// fails, it yields the error and stops.
	List(ctx context.Context, prefix string) iter.Seq2[Entry, error]

	// Put stores the `size` bytes read from `body` at `key`, unless there's already an entry there.
	// To replace an entry, delete it first. A `size` of -1 means `body` is read to its end.
	Put(ctx context.Context, key string, body io.Reader, size int64) error

	// Stat returns the size in bytes of the entry at `key` without reading it. It returns
	// `ErrNotFound` if there's no entry.
	Stat(ctx context.Context, key string) (int64, error)
}

// Entry is an entry a store lists.
type Entry struct {
	// Key is where the entry is stored.
	Key string

	// Modified is when the entry was stored, to the precision the store keeps: S3's is a second.
	Modified time.Time
}
