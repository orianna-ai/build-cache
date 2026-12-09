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
	"time"

	"github.com/orianna-ai/build-cache/store"
)

// Store is a `store.Store` that keeps its entries in memory. Nothing survives a restart, so it's
// for tests and for trying a cache locally without a bucket. Construct one with `NewStore`.
type Store struct {
	entries map[string]entry
	mutex   sync.RWMutex
}

// entry is an entry's contents and when it was stored.
type entry struct {
	data     []byte
	modified time.Time
}

// NewStore constructs a store with the entries in `config`, which it records as stored now.
func NewStore(config Config) *Store {
	entries := map[string]entry{}

	for key, data := range config.Entries {
		entries[key] = entry{data: bytes.Clone(data), modified: time.Now()}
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

	return io.NopCloser(bytes.NewReader(entry.data)), int64(len(entry.data)), nil
}

// List yields the entries whose keys start with `prefix`, in key order.
func (m *Store) List(ctx context.Context, prefix string) iter.Seq2[store.Entry, error] {
	return func(yield func(store.Entry, error) bool) {
		m.mutex.RLock()

		var entries []store.Entry
		for key, entry := range m.entries {
			if strings.HasPrefix(key, prefix) {
				entries = append(entries, store.Entry{Key: key, Modified: entry.modified})
			}
		}

		m.mutex.RUnlock()

		slices.SortFunc(entries, func(a, b store.Entry) int { return strings.Compare(a.Key, b.Key) })

		for _, entry := range entries {
			if !yield(entry, nil) {
				return
			}
		}
	}
}

// Put stores `body` at `key` unless there's already an entry there. It fails if `body` isn't
// `size` bytes, unless `size` is -1.
func (m *Store) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}

	if size >= 0 && int64(len(data)) != size {
		return fmt.Errorf("%q is %d bytes, want %d", key, len(data), size)
	}

	m.mutex.Lock()
	defer m.mutex.Unlock()

	if _, found := m.entries[key]; !found {
		m.entries[key] = entry{data: data, modified: time.Now()}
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

	return int64(len(entry.data)), nil
}
