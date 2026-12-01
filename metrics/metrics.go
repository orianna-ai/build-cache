package metrics

import (
	"context"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const (
	// Hit is the outcome of a read that found its entry.
	Hit = "hit"

	// Miss is the outcome of a read that found no entry.
	Miss = "miss"

	// OK is the outcome of a write or delete that succeeded.
	OK = "ok"

	// Error is the outcome of a request that failed.
	Error = "error"
)

var meter = otel.Meter("github.com/orianna-ai/build-cache")

var requestDuration = must(meter.Float64Histogram(
	"build_cache.request.duration",
	metric.WithDescription("Time to answer a request from a build tool."),
	metric.WithUnit("s"),
))

var requestsActive = must(meter.Int64UpDownCounter(
	"build_cache.requests.active",
	metric.WithDescription("Requests from build tools being answered."),
	metric.WithUnit("{request}"),
))

var storeDuration = must(meter.Float64Histogram(
	"build_cache.store.duration",
	metric.WithDescription("Time to complete a request to the store."),
	metric.WithUnit("s"),
))

// Request measures a request from a build tool, from `StartRequest` to `End`.
type Request struct {
	attributes []attribute.KeyValue
	start      time.Time
}

// StartRequest starts measuring a request from a build tool that speaks `protocol`, such as `http`
// or `llvm`, for `operation`, such as `get` or `GetValue`.
func StartRequest(ctx context.Context, protocol string, operation string) *Request {
	request := &Request{
		attributes: []attribute.KeyValue{
			attribute.String("build_cache.protocol", protocol),
			attribute.String("build_cache.operation", operation),
		},
		start: time.Now(),
	}

	requestsActive.Add(ctx, 1, metric.WithAttributes(request.attributes[0]))

	return request
}

// End records the request's duration with its `outcome`: `Hit`, `Miss`, `OK` or `Error`.
func (r *Request) End(ctx context.Context, outcome string) {
	requestsActive.Add(ctx, -1, metric.WithAttributes(r.attributes[0]))

	requestDuration.Record(
		ctx,
		time.Since(r.start).Seconds(),
		metric.WithAttributes(append(r.attributes, attribute.String("build_cache.outcome", outcome))...),
	)
}

func must[T any](instrument T, err error) T {
	if err != nil {
		panic(err)
	}

	return instrument
}
