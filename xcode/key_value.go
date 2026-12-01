package xcode

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"

	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"

	keyvaluev1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/keyvalue/v1"
	"github.com/orianna-ai/build-cache/storage"
)

// KeyValue serves `KeyValueDB`, which maps the key of a compilation to the ids of the objects it
// produced. Xcode looks a compilation up here before it compiles, so a miss is the common case and
// must be cheap: it's a single request to storage.
type KeyValue struct {
	keyvaluev1.UnimplementedKeyValueDBServer

	Logger  *zap.Logger
	Storage storage.Storage
}

func (k *KeyValue) GetValue(
	ctx context.Context,
	request *keyvaluev1.GetValueRequest,
) (*keyvaluev1.GetValueResponse, error) {
	value, err := k.get(ctx, request.GetKey())
	if errors.Is(err, storage.ErrNotFound) {
		return &keyvaluev1.GetValueResponse{Outcome: keyvaluev1.GetValueResponse_KEY_NOT_FOUND}, nil
	} else if err != nil {
		k.Logger.Warn("failed to get value", zap.Binary("key", request.GetKey()), zap.Error(err))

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

func (k *KeyValue) PutValue(
	ctx context.Context,
	request *keyvaluev1.PutValueRequest,
) (*keyvaluev1.PutValueResponse, error) {
	value, err := proto.Marshal(request.GetValue())
	if err == nil {
		err = k.Storage.Put(ctx, valueKey(request.GetKey()), bytes.NewReader(value), int64(len(value)))
	}

	if err != nil {
		k.Logger.Warn("failed to put value", zap.Binary("key", request.GetKey()), zap.Error(err))

		return &keyvaluev1.PutValueResponse{
			Error: &keyvaluev1.ResponseError{Description: err.Error()},
		}, nil
	}

	return &keyvaluev1.PutValueResponse{}, nil
}

func (k *KeyValue) get(ctx context.Context, key []byte) (*keyvaluev1.Value, error) {
	body, _, err := k.Storage.Get(ctx, valueKey(key))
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

func valueKey(key []byte) string {
	return "xcode/kv/" + hex.EncodeToString(key)
}
