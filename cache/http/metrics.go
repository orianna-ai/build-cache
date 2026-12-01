package http

import (
	"context"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var requestDuration metric.Float64Histogram

var activeRequests metric.Int64UpDownCounter

func init() {
	meter := otel.Meter("github.com/orianna-ai/build-cache/cache/http")

	var err error

	requestDuration, err = meter.Float64Histogram(
		"build_cache.http.request.duration",
		metric.WithDescription("Time to answer a request from a build tool."),
		metric.WithUnit("s"),
	)
	if err != nil {
		panic(err)
	}

	activeRequests, err = meter.Int64UpDownCounter(
		"build_cache.http.active_requests",
		metric.WithDescription("Requests from build tools being answered."),
		metric.WithUnit("{request}"),
	)
	if err != nil {
		panic(err)
	}
}

// startRequest starts measuring a request for `operation`, and returns a function that records it
// with its outcome: `hit`, `miss`, `ok` or `error`.
func startRequest(ctx context.Context, operation string) func(outcome string) {
	start := time.Now()

	activeRequests.Add(ctx, 1)

	return func(outcome string) {
		activeRequests.Add(ctx, -1)

		requestDuration.Record(
			ctx,
			time.Since(start).Seconds(),
			metric.WithAttributes(
				attribute.String("build_cache.operation", operation),
				attribute.String("build_cache.outcome", outcome),
			),
		)
	}
}
