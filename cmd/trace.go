package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"github.com/orianna-ai/build-cache/store"
)

type traceEntry struct {
	Op      string `json:"op"`
	Key     string `json:"key"`
	Start   int64  `json:"start"`
	End     int64  `json:"end"`
	Outcome string `json:"outcome"`
	Size    int64  `json:"size"`
}

type traceStore struct {
	store   store.Store
	mutex   sync.Mutex
	encoder *json.Encoder
}

func newTraceStore(inner store.Store, path string) (*traceStore, error) {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}

	return &traceStore{store: inner, encoder: json.NewEncoder(file)}, nil
}

func (t *traceStore) record(op string, key string, start time.Time, size int64, err error) {
	outcome := "ok"
	if errors.Is(err, store.ErrNotFound) {
		outcome = "miss"
	} else if err != nil {
		outcome = "error"
	}

	t.mutex.Lock()
	defer t.mutex.Unlock()

	_ = t.encoder.Encode(traceEntry{Op: op, Key: key, Start: start.UnixNano(), End: time.Now().UnixNano(), Outcome: outcome, Size: size})
}

func (t *traceStore) Delete(ctx context.Context, key string) error {
	start := time.Now()
	err := t.store.Delete(ctx, key)
	t.record("delete", key, start, 0, err)

	return err
}

func (t *traceStore) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	start := time.Now()

	body, size, err := t.store.Get(ctx, key)
	if err != nil {
		t.record("get", key, start, 0, err)
		return nil, 0, err
	}

	return &traceBody{ReadCloser: body, done: func() { t.record("get", key, start, size, nil) }}, size, nil
}

func (t *traceStore) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	start := time.Now()
	err := t.store.Put(ctx, key, body, size)
	t.record("put", key, start, size, err)

	return err
}

func (t *traceStore) Stat(ctx context.Context, key string) (int64, error) {
	start := time.Now()
	size, err := t.store.Stat(ctx, key)
	t.record("stat", key, start, size, err)

	return size, err
}

type traceBody struct {
	io.ReadCloser
	once sync.Once
	done func()
}

func (b *traceBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.done)

	return err
}
