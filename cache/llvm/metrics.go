package llvm

import (
	"context"
	"path"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"google.golang.org/grpc"

	casv1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/cas/v1"
	keyvaluev1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/keyvalue/v1"
)

var requestDuration metric.Float64Histogram

var requestsActive metric.Int64UpDownCounter

func init() {
	meter := otel.Meter("github.com/orianna-ai/build-cache/cache/llvm")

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

// measure is a gRPC interceptor that records every request with its outcome, which LLVM's protocol
// reports in the response rather than as a gRPC status.
func measure(
	ctx context.Context,
	request any,
	info *grpc.UnaryServerInfo,
	handler grpc.UnaryHandler,
) (any, error) {
	protocol := attribute.String("build_cache.protocol", "llvm")
	start := time.Now()

	requestsActive.Add(ctx, 1, metric.WithAttributes(protocol))

	response, err := handler(ctx, request)

	requestsActive.Add(ctx, -1, metric.WithAttributes(protocol))

	requestDuration.Record(
		ctx,
		time.Since(start).Seconds(),
		metric.WithAttributes(
			protocol,
			attribute.String("build_cache.operation", path.Base(info.FullMethod)),
			attribute.String("build_cache.outcome", outcome(response, err)),
		),
	)

	return response, err
}

func outcome(response any, err error) string {
	if err != nil {
		return "error"
	}

	switch response := response.(type) {
	case *keyvaluev1.GetValueResponse:
		switch response.GetOutcome() {
		case keyvaluev1.GetValueResponse_SUCCESS:
			return "hit"
		case keyvaluev1.GetValueResponse_KEY_NOT_FOUND:
			return "miss"
		}

	case *casv1.CASGetResponse:
		switch response.GetOutcome() {
		case casv1.CASGetResponse_SUCCESS:
			return "hit"
		case casv1.CASGetResponse_OBJECT_NOT_FOUND:
			return "miss"
		}

	case *casv1.CASLoadResponse:
		switch response.GetOutcome() {
		case casv1.CASLoadResponse_SUCCESS:
			return "hit"
		case casv1.CASLoadResponse_OBJECT_NOT_FOUND:
			return "miss"
		}

	case *keyvaluev1.PutValueResponse:
		if response.GetError() == nil {
			return "ok"
		}

	case *casv1.CASPutResponse:
		if response.GetError() == nil {
			return "ok"
		}

	case *casv1.CASSaveResponse:
		if response.GetError() == nil {
			return "ok"
		}
	}

	return "error"
}
