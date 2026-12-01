package metrics

import (
	"context"
	"os"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/orianna-ai/build-cache/store/memory"
)

var reader = sdkmetric.NewManualReader()

func TestMain(m *testing.M) {
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))

	os.Exit(m.Run())
}

// count returns how many measurements `name` has recorded with all of `attributes`.
func count(t *testing.T, name string, attributes ...attribute.KeyValue) uint64 {
	var data metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &data); err != nil {
		t.Fatal(err)
	}

	var total uint64

	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			histogram, ok := m.Data.(metricdata.Histogram[float64])
			if m.Name != name || !ok {
				continue
			}

			for _, point := range histogram.DataPoints {
				matches := true

				for _, want := range attributes {
					if got, found := point.Attributes.Value(want.Key); !found || got != want.Value {
						matches = false
					}
				}

				if matches {
					total += point.Count
				}
			}
		}
	}

	return total
}

// TestRequest checks that a request's duration is recorded with its protocol, operation and
// outcome.
func TestRequest(t *testing.T) {
	ctx := context.Background()

	StartRequest(ctx, "test", "get").End(ctx, Hit)
	StartRequest(ctx, "test", "get").End(ctx, Miss)
	StartRequest(ctx, "test", "get").End(ctx, Miss)

	tests := []struct {
		name    string
		outcome string
		want    uint64
	}{
		{name: "hits", outcome: Hit, want: 1},
		{name: "misses", outcome: Miss, want: 2},
		{name: "errors", outcome: Error, want: 0},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := count(
				t,
				"build_cache.request.duration",
				attribute.String("build_cache.protocol", "test"),
				attribute.String("build_cache.operation", "get"),
				attribute.String("build_cache.outcome", test.outcome),
			)

			if got != test.want {
				t.Fatalf("got %d, want %d", got, test.want)
			}
		})
	}
}

// TestStore checks that requests to the store are recorded with their operation and outcome, and
// that a missing entry is a miss rather than an error.
func TestStore(t *testing.T) {
	ctx := context.Background()

	s := &Store{
		Store: memory.NewStore(memory.Config{
			Entries: map[string][]byte{"key": []byte("hello")},
		}),
	}

	if _, err := s.Stat(ctx, "key"); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Stat(ctx, "missing"); err == nil {
		t.Fatal("got no error for a missing key, want store.ErrNotFound")
	}

	tests := []struct {
		name    string
		outcome string
		want    uint64
	}{
		{name: "hit", outcome: Hit, want: 1},
		{name: "miss", outcome: Miss, want: 1},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := count(
				t,
				"build_cache.store.duration",
				attribute.String("build_cache.operation", "stat"),
				attribute.String("build_cache.outcome", test.outcome),
			)

			if got != test.want {
				t.Fatalf("got %d, want %d", got, test.want)
			}
		})
	}
}
