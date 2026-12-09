package memory

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"iter"
	"slices"
	"strings"
	"sync"

	"github.com/orianna-ai/build-cache/store"
)

// Store is a `store.Store` that keeps its entries in memory. Nothing survives a restart, so it's
// for tests and for trying a cache locally without a bucket. Construct one with `NewStore`.
type Store struct {
	entries map[string][]byte
	mutex   sync.RWMutex
}

// NewStore constructs a store with the entries in `config`.
func NewStore(config Config) *Store {
	entries := map[string][]byte{}

	for key, entry := range config.Entries {
		entries[key] = bytes.Clone(entry)
	}

	return &Store{entries: entries}
}

// Delete removes the entry at `key`, if there is one.
func (m *Store) Delete(ctx context.Context, key string) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	delete(m.entries, key)

	return nil
}

// Get returns the entry at `key`, or `store.ErrNotFound` if there's none.
func (m *Store) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	entry, found := m.entries[key]
	if !found {
		return nil, 0, store.ErrNotFound
	}

	return io.NopCloser(bytes.NewReader(entry)), int64(len(entry)), nil
}

// List yields the keys that start with `prefix`, in byte order.
func (m *Store) List(ctx context.Context, prefix string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		m.mutex.RLock()

		var keys []string
		for key := range m.entries {
			if strings.HasPrefix(key, prefix) {
				keys = append(keys, key)
			}
		}

		m.mutex.RUnlock()

		slices.Sort(keys)

		for _, key := range keys {
			if !yield(key, nil) {
				return
			}
		}
	}
}

// Put stores `body` at `key` unless there's already an entry there. It fails if `body` isn't
// `size` bytes, unless `size` is -1.
func (m *Store) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	entry, err := io.ReadAll(body)
	if err != nil {
		return err
	}

	if size >= 0 && int64(len(entry)) != size {
		return fmt.Errorf("%q is %d bytes, want %d", key, len(entry), size)
	}

	m.mutex.Lock()
	defer m.mutex.Unlock()

	if _, found := m.entries[key]; !found {
		m.entries[key] = entry
	}

	return nil
}

// Stat returns the size of the entry at `key`, or `store.ErrNotFound` if there's none.
func (m *Store) Stat(ctx context.Context, key string) (int64, error) {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	entry, found := m.entries[key]
	if !found {
		return 0, store.ErrNotFound
	}

	return int64(len(entry)), nil
}
