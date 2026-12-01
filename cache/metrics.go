package cache

import (
	"context"
	"errors"
	"io"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/orianna-ai/build-cache/store"
)

var storeDuration metric.Float64Histogram

func init() {
	var err error

	storeDuration, err = otel.Meter("github.com/orianna-ai/build-cache/cache").Float64Histogram(
		"build_cache.store.request.duration",
		metric.WithDescription("Time for the store to answer a request."),
		metric.WithUnit("s"),
	)
	if err != nil {
		panic(err)
	}
}

// measuredStore records the duration and outcome of every request to the store it wraps.
type measuredStore struct {
	store store.Store
}

func (s *measuredStore) Delete(ctx context.Context, key string) error {
	start := time.Now()
	err := s.store.Delete(ctx, key)
	recordStore(ctx, "delete", start, err)

	return err
}

func (s *measuredStore) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	start := time.Now()
	body, size, err := s.store.Get(ctx, key)
	recordStore(ctx, "get", start, err)

	return body, size, err
}

func (s *measuredStore) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	start := time.Now()
	err := s.store.Put(ctx, key, body, size)
	recordStore(ctx, "put", start, err)

	return err
}

func (s *measuredStore) Stat(ctx context.Context, key string) (int64, error) {
	start := time.Now()
	size, err := s.store.Stat(ctx, key)
	recordStore(ctx, "stat", start, err)

	return size, err
}

func recordStore(ctx context.Context, operation string, start time.Time, err error) {
	outcome := "ok"
	if errors.Is(err, store.ErrNotFound) {
		outcome = "miss"
	} else if err != nil {
		outcome = "error"
	} else if operation == "get" || operation == "stat" {
		outcome = "hit"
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
