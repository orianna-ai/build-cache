package llvm

import (
	casv1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/cas/v1"
	keyvaluev1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/keyvalue/v1"
	"github.com/orianna-ai/build-cache/metrics"
)

func outcome(response any, err error) string {
	if err != nil {
		return metrics.Error
	}

	switch response := response.(type) {
	case *keyvaluev1.GetValueResponse:
		switch response.GetOutcome() {
		case keyvaluev1.GetValueResponse_SUCCESS:
			return metrics.Hit
		case keyvaluev1.GetValueResponse_KEY_NOT_FOUND:
			return metrics.Miss
		}

	case *casv1.CASGetResponse:
		switch response.GetOutcome() {
		case casv1.CASGetResponse_SUCCESS:
			return metrics.Hit
		case casv1.CASGetResponse_OBJECT_NOT_FOUND:
			return metrics.Miss
		}

	case *casv1.CASLoadResponse:
		switch response.GetOutcome() {
		case casv1.CASLoadResponse_SUCCESS:
			return metrics.Hit
		case casv1.CASLoadResponse_OBJECT_NOT_FOUND:
			return metrics.Miss
		}

	case *keyvaluev1.PutValueResponse:
		if response.GetError() == nil {
			return metrics.OK
		}

	case *casv1.CASPutResponse:
		if response.GetError() == nil {
			return metrics.OK
		}

	case *casv1.CASSaveResponse:
		if response.GetError() == nil {
			return metrics.OK
		}
	}

	return metrics.Error
}
