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

// operations maps each method of the LLVM cache to what it does for Xcode: a `lookup` asks whether
// a compilation has been done before, a `read` fetches an object by its id, and a `write` stores a
// value or an object.
var operations = map[string]string{
	"GetValue": "lookup",
	"Get":      "read",
	"Load":     "read",
	"PutValue": "write",
	"Put":      "write",
	"Save":     "write",
}

// requestDuration is how long each request from Xcode took to answer. Every cache is meant to
// record its requests under this name, told apart by `build_cache.tool`.
var requestDuration = newRequestDuration()

// newRequestDuration creates `requestDuration` on the global meter provider, which records nothing
// until `serve` sets one that exports.
func newRequestDuration() metric.Float64Histogram {
	duration, err := otel.Meter("github.com/orianna-ai/build-cache/cache/llvm").Float64Histogram(
		"build_cache.request.duration",
		metric.WithDescription("Time to answer a request from a build tool."),
		metric.WithUnit("s"),
	)
	if err != nil {
		panic(err)
	}

	return duration
}

// measure is a gRPC interceptor that records how long each request took in
// `build_cache.request.duration`, with its operation and its outcome. The count of lookups that hit
// over the count that hit or missed is Xcode's hit rate.
func measure(
	ctx context.Context,
	request any,
	info *grpc.UnaryServerInfo,
	handler grpc.UnaryHandler,
) (any, error) {
	start := time.Now()

	response, err := handler(ctx, request)

	requestDuration.Record(
		ctx,
		time.Since(start).Seconds(),
		metric.WithAttributes(
			attribute.String("build_cache.tool", "xcode"),
			attribute.String("build_cache.operation", operations[path.Base(info.FullMethod)]),
			attribute.String("build_cache.outcome", outcome(response, err)),
		),
	)

	return response, err
}

// outcome is how a request ended: a `hit` or a `miss` for a lookup or a read, `ok` for a write, or
// `error`. LLVM's protocol reports it in the response rather than as a gRPC status, so a miss and
// an error both have the status `OK`.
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
