package metrics

import (
	"context"
	"errors"
	"io"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/orianna-ai/build-cache/store"
)

// Store is a `store.Store` that records the duration and outcome of every request to the store it
// wraps.
type Store struct {
	Store store.Store
}

func (s *Store) Delete(ctx context.Context, key string) error {
	start := time.Now()
	err := s.Store.Delete(ctx, key)
	recordStore(ctx, "delete", start, err)

	return err
}

func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	start := time.Now()
	body, size, err := s.Store.Get(ctx, key)
	recordStore(ctx, "get", start, err)

	return body, size, err
}

func (s *Store) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	start := time.Now()
	err := s.Store.Put(ctx, key, body, size)
	recordStore(ctx, "put", start, err)

	return err
}

func (s *Store) Stat(ctx context.Context, key string) (int64, error) {
	start := time.Now()
	size, err := s.Store.Stat(ctx, key)
	recordStore(ctx, "stat", start, err)

	return size, err
}

func recordStore(ctx context.Context, operation string, start time.Time, err error) {
	outcome := OK
	if errors.Is(err, store.ErrNotFound) {
		outcome = Miss
	} else if err != nil {
		outcome = Error
	} else if operation == "get" || operation == "stat" {
		outcome = Hit
	}

	storeDuration.Record(
		ctx,
		time.Since(start).Seconds(),
		metric.WithAttributes(
			attribute.String("build_cache.operation", operation),
			attribute.String("build_cache.outcome", outcome),
		),
	)
}
