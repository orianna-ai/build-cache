package cache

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

// TestMeasuredStore checks that requests to the store are recorded with their operation and
// outcome, and that a missing entry is a miss rather than an error.
func TestMeasuredStore(t *testing.T) {
	ctx := context.Background()

	s := &measuredStore{
		store: memory.NewStore(memory.Config{
			Entries: map[string][]byte{"key": []byte("hello")},
		}),
	}

	if _, err := s.Stat(ctx, "key"); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Stat(ctx, "missing"); err == nil {
		t.Fatal("got no error for a missing key, want store.ErrNotFound")
	}

	var data metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &data); err != nil {
		t.Fatal(err)
	}

	got := map[string]uint64{}

	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			histogram, ok := m.Data.(metricdata.Histogram[float64])
			if m.Name != "build_cache.store.request.duration" || !ok {
				continue
			}

			for _, point := range histogram.DataPoints {
				if operation, _ := point.Attributes.Value("build_cache.operation"); operation != attribute.StringValue("stat") {
					continue
				}

				outcome, _ := point.Attributes.Value("build_cache.outcome")
				got[outcome.AsString()] += point.Count
			}
		}
	}

	if got["hit"] != 1 || got["miss"] != 1 || len(got) != 2 {
		t.Fatalf("got %v, want one hit and one miss", got)
	}
}
