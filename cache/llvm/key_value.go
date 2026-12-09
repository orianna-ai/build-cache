package llvm

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"

	"google.golang.org/protobuf/proto"

	keyvaluev1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/keyvalue/v1"
	"github.com/orianna-ai/build-cache/store"
)

// keyValueService serves `KeyValueDB`, which maps the key of a compilation to the ids of the
// objects it produced. Xcode looks a compilation up here before it compiles, so a miss is the
// common case and must be cheap: it's a single request to the store.
type keyValueService struct {
	keyvaluev1.UnimplementedKeyValueDBServer
	*Cache
}

// GetValue returns the ids of the objects a compilation produced.
func (k *keyValueService) GetValue(
	ctx context.Context,
	request *keyvaluev1.GetValueRequest,
) (*keyvaluev1.GetValueResponse, error) {
	value, err := k.get(ctx, request.GetKey())
	if errors.Is(err, store.ErrNotFound) {
		return &keyvaluev1.GetValueResponse{Outcome: keyvaluev1.GetValueResponse_KEY_NOT_FOUND}, nil
	} else if err != nil {
		k.Logger.Warn("failed to get value", slog.Any("key", request.GetKey()), slog.Any("error", err))

		return &keyvaluev1.GetValueResponse{
			Contents: &keyvaluev1.GetValueResponse_Error{
				Error: &keyvaluev1.ResponseError{Description: err.Error()},
			},
			Outcome: keyvaluev1.GetValueResponse_ERROR,
		}, nil
	}

	return &keyvaluev1.GetValueResponse{
		Contents: &keyvaluev1.GetValueResponse_Value{Value: value},
		Outcome:  keyvaluev1.GetValueResponse_SUCCESS,
	}, nil
}

// PutValue records the ids of the objects a compilation produced.
func (k *keyValueService) PutValue(
	ctx context.Context,
	request *keyvaluev1.PutValueRequest,
) (*keyvaluev1.PutValueResponse, error) {
	value, err := proto.Marshal(request.GetValue())
	if err == nil {
		err = k.Store.Put(ctx, valueKey(request.GetKey()), bytes.NewReader(value), int64(len(value)))
	}

	if err != nil {
		k.Logger.Warn("failed to put value", slog.Any("key", request.GetKey()), slog.Any("error", err))

		return &keyvaluev1.PutValueResponse{
			Error: &keyvaluev1.ResponseError{Description: err.Error()},
		}, nil
	}

	return &keyvaluev1.PutValueResponse{}, nil
}

// get reads and decodes the value at `key`.
func (k *keyValueService) get(ctx context.Context, key []byte) (*keyvaluev1.Value, error) {
	body, _, err := k.Store.Get(ctx, valueKey(key))
	if err != nil {
		return nil, err
	}
	defer body.Close()

	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}

	value := &keyvaluev1.Value{}
	if err := proto.Unmarshal(data, value); err != nil {
		return nil, err
	}

	return value, nil
}

// valueKey is the key a value is stored under.
func valueKey(key []byte) string {
	return "llvm/kv/" + hex.EncodeToString(key)
}
