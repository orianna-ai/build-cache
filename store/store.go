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
	// Delete removes the entry at `key`. Deleting a key with no entry is not an error.
	Delete(ctx context.Context, key string) error

	// Get opens the entry at `key` and returns it with its size in bytes. The caller must close
	// it. It returns `ErrNotFound` if there's no entry.
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)

	// Put stores the `size` bytes read from `body` at `key`, unless there's already an entry there.
	// To replace an entry, delete it first. A `size` of -1 means `body` is read to its end.
	Put(ctx context.Context, key string, body io.Reader, size int64, options ...PutOption) error

	// Stat returns the size in bytes of the entry at `key` without reading it. It returns
	// `ErrNotFound` if there's no entry.
	Stat(ctx context.Context, key string) (int64, error)
}

// PutOption sets how `Put` stores an entry.
type PutOption func(*PutOptions)

// PutOptions are what a `Put`'s options set.
type PutOptions struct {
	// CacheControl is the `Cache-Control` header a store that serves its entries over HTTP sends
	// with the entry, or "" for its default.
	CacheControl string
}

// WithCacheControl serves the entry with `value` as its `Cache-Control` header.
func WithCacheControl(value string) PutOption {
	return func(options *PutOptions) {
		options.CacheControl = value
	}
}

// NewPutOptions applies `options` in order.
func NewPutOptions(options []PutOption) PutOptions {
	var result PutOptions
	for _, option := range options {
		option(&result)
	}

	return result
}
