package store

import (
	"context"
	"errors"
	"io"
)

// ErrNotFound is returned when a key has no entry. It's a cache miss, not a failure, so callers
// must keep it apart from every other error: a miss means the build does the work itself, but an
// error means the store couldn't be reached.
var ErrNotFound = errors.New("not found")

// Store is a flat namespace of immutable entries. Entries are streamed in and out rather than held
// in memory, because a single entry can be a large object file or archive.
type Store interface {
	// Create stores the `size` bytes read from `body` at `key`, unless there's already an entry
	// there, which it keeps without error. It's for content-addressed keys, whose entry can only
	// ever be the same bytes, so any entry already there is as good as the new one. A caller that
	// can't trust an entry it reads must delete it, because `Create` doesn't replace it. A `size` of
	// -1 means the size isn't known up front, and `body` is read to its end.
	Create(ctx context.Context, key string, body io.Reader, size int64) error

	// Delete removes the entry at `key`. Deleting a key with no entry is not an error.
	Delete(ctx context.Context, key string) error

	// Get opens the entry at `key` and returns it with its size in bytes. The caller must close
	// it. It returns `ErrNotFound` if there's no entry.
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)

	// Put stores the `size` bytes read from `body` at `key`, replacing any entry already there. A
	// `size` of -1 means the size isn't known up front, and `body` is read to its end.
	Put(ctx context.Context, key string, body io.Reader, size int64) error

	// Stat returns the size in bytes of the entry at `key` without reading it. It returns
	// `ErrNotFound` if there's no entry.
	Stat(ctx context.Context, key string) (int64, error)
}
