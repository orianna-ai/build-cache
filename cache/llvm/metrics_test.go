package llvm

import (
	"context"
	"log/slog"
	"testing"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"google.golang.org/grpc"

	casv1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/cas/v1"
	keyvaluev1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/keyvalue/v1"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestMeasure checks that a lookup that misses, a write, a lookup that hits and a read that misses
// are each recorded once in `build_cache.request.duration`, as Xcode's, with their operation and
// outcome.
func TestMeasure(t *testing.T) {
	ctx := context.Background()
	reader := sdkmetric.NewManualReader()

	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))

	conn := serve(t, memory.NewStore(memory.Config{}), slog.New(slog.DiscardHandler))
	keyValue := keyvaluev1.NewKeyValueDBClient(conn)

	if _, err := keyValue.GetValue(ctx, &keyvaluev1.GetValueRequest{Key: []byte("key")}, grpc.WaitForReady(true)); err != nil {
		t.Fatal(err)
	}

	if _, err := keyValue.PutValue(ctx, &keyvaluev1.PutValueRequest{Key: []byte("key"), Value: &keyvaluev1.Value{}}); err != nil {
		t.Fatal(err)
	}

	if _, err := keyValue.GetValue(ctx, &keyvaluev1.GetValueRequest{Key: []byte("key")}); err != nil {
		t.Fatal(err)
	}

	id := &casv1.CASDataID{Id: make([]byte, 32)}
	if _, err := casv1.NewCASDBServiceClient(conn).Load(ctx, &casv1.CASLoadRequest{CasId: id}); err != nil {
		t.Fatal(err)
	}

	got := map[[2]string]uint64{}

	var metrics metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &metrics); err != nil {
		t.Fatal(err)
	}

	for _, scope := range metrics.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != "build_cache.request.duration" {
				continue
			}

			for _, point := range m.Data.(metricdata.Histogram[float64]).DataPoints {
				tool, _ := point.Attributes.Value("build_cache.tool")
				if tool.AsString() != "xcode" {
					t.Errorf("got tool %q, want %q", tool.AsString(), "xcode")
				}

				operation, _ := point.Attributes.Value("build_cache.operation")
				outcome, _ := point.Attributes.Value("build_cache.outcome")
				got[[2]string{operation.AsString(), outcome.AsString()}] += point.Count
			}
		}
	}

	want := [][2]string{{"lookup", "miss"}, {"write", "ok"}, {"lookup", "hit"}, {"read", "miss"}}
	for _, key := range want {
		if got[key] != 1 {
			t.Errorf("got %d requests recorded as %v, want 1", got[key], key)
		}
	}

	if len(got) != len(want) {
		t.Errorf("got %v, want only %v", got, want)
	}
}
