package http

import (
	"context"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var requestDuration metric.Float64Histogram

var requestsActive metric.Int64UpDownCounter

func init() {
	meter := otel.Meter("github.com/orianna-ai/build-cache/cache/http")

	var err error

	requestDuration, err = meter.Float64Histogram(
		"build_cache.request.duration",
		metric.WithDescription("Time to answer a request from a build tool."),
		metric.WithUnit("s"),
	)
	if err != nil {
		panic(err)
	}

	requestsActive, err = meter.Int64UpDownCounter(
		"build_cache.requests.active",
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
	protocol := attribute.String("build_cache.protocol", "http")
	start := time.Now()

	requestsActive.Add(ctx, 1, metric.WithAttributes(protocol))

	return func(outcome string) {
		requestsActive.Add(ctx, -1, metric.WithAttributes(protocol))

		requestDuration.Record(
			ctx,
			time.Since(start).Seconds(),
			metric.WithAttributes(
				protocol,
				attribute.String("build_cache.operation", operation),
				attribute.String("build_cache.outcome", outcome),
			),
		)
	}
}
