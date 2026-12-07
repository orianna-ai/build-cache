package bazel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	executionv2 "github.com/bazelbuild/remote-apis/build/bazel/remote/execution/v2"

	"github.com/orianna-ai/build-cache/store"
)

// actionCacheService serves `ActionCache`, which maps the digest of an action to its result: the
// digests of the outputs it produced. A result is stored as the message Bazel sent, which is also
// what Bazel sends the HTTP cache.
type actionCacheService struct {
	executionv2.UnimplementedActionCacheServer
	*Cache
}

// GetActionResult answers with the result of an action, or `NotFound` if there's none. A result
// the store fails to read is a miss too, so the build runs the action rather than fail.
func (a *actionCacheService) GetActionResult(
	ctx context.Context,
	request *executionv2.GetActionResultRequest,
) (*executionv2.ActionResult, error) {
	hash := request.GetActionDigest().GetHash()
	if !validHash(hash) {
		return nil, status.Errorf(codes.InvalidArgument, "%q is not a SHA-256 hash", hash)
	}

	result, err := a.load(ctx, hash)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			a.Logger.Warn("failed to get action result", slog.String("hash", hash), slog.Any("error", err))
		}

		return nil, status.Error(codes.NotFound, "action result not found")
	}

	return result, nil
}

func (a *actionCacheService) UpdateActionResult(
	ctx context.Context,
	request *executionv2.UpdateActionResultRequest,
) (*executionv2.ActionResult, error) {
	hash := request.GetActionDigest().GetHash()
	if !validHash(hash) {
		return nil, status.Errorf(codes.InvalidArgument, "%q is not a SHA-256 hash", hash)
	}

	data, err := proto.Marshal(request.GetActionResult())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	if err := a.Store.Put(ctx, actionKey(hash), bytes.NewReader(data), int64(len(data))); err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}

	return request.GetActionResult(), nil
}

func (a *actionCacheService) load(ctx context.Context, hash string) (*executionv2.ActionResult, error) {
	body, _, err := a.Store.Get(ctx, actionKey(hash))
	if err != nil {
		return nil, err
	}
	defer body.Close()

	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}

	result := &executionv2.ActionResult{}
	if err := proto.Unmarshal(data, result); err != nil {
		return nil, err
	}

	return result, nil
}
