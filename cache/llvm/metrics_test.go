package llvm

import (
	"errors"
	"testing"

	casv1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/cas/v1"
	keyvaluev1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/keyvalue/v1"
)

// TestOutcome checks that each response is classified by the outcome LLVM's protocol reports in it.
func TestOutcome(t *testing.T) {
	tests := []struct {
		name     string
		response any
		err      error
		want     string
	}{
		{name: "value hit", response: &keyvaluev1.GetValueResponse{Outcome: keyvaluev1.GetValueResponse_SUCCESS}, want: "hit"},
		{name: "value miss", response: &keyvaluev1.GetValueResponse{Outcome: keyvaluev1.GetValueResponse_KEY_NOT_FOUND}, want: "miss"},
		{name: "value error", response: &keyvaluev1.GetValueResponse{Outcome: keyvaluev1.GetValueResponse_ERROR}, want: "error"},
		{name: "object hit", response: &casv1.CASLoadResponse{Outcome: casv1.CASLoadResponse_SUCCESS}, want: "hit"},
		{name: "object miss", response: &casv1.CASGetResponse{Outcome: casv1.CASGetResponse_OBJECT_NOT_FOUND}, want: "miss"},
		{name: "put", response: &casv1.CASPutResponse{}, want: "ok"},
		{name: "put error", response: &keyvaluev1.PutValueResponse{Error: &keyvaluev1.ResponseError{}}, want: "error"},
		{name: "grpc error", err: errors.New("failed"), want: "error"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := outcome(test.response, test.err); got != test.want {
				t.Fatalf("got %s, want %s", got, test.want)
			}
		})
	}
}
