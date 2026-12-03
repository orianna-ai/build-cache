package llvm

import (
	"context"
	"net"
	"path/filepath"
	"testing"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	casv1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/cas/v1"
	keyvaluev1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/keyvalue/v1"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestServe checks that both of Xcode's services answer on the socket, the way Xcode reaches
// them.
func TestServe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	path := filepath.Join(t.TempDir(), "xcode.sock")

	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}

	cache := &Cache{
		Logger: zap.NewNop(),
		Store:  memory.NewStore(memory.Config{}),
	}

	done := make(chan error)
	go func() {
		done <- cache.Serve(ctx, listener)
	}()

	t.Cleanup(func() {
		cancel()

		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	conn, err := grpc.NewClient("unix://"+path, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	saved, err := casv1.NewCASDBServiceClient(conn).Save(
		ctx,
		&casv1.CASSaveRequest{
			Data: &casv1.CASBlob{
				Blob: &casv1.CASBytes{Contents: &casv1.CASBytes_Data{Data: []byte("hello")}},
			},
		},
		grpc.WaitForReady(true),
	)
	if err != nil {
		t.Fatal(err)
	}

	if saved.GetCasId() == nil {
		t.Fatalf("got error %q from save, want an id", saved.GetError().GetDescription())
	}

	got, err := keyvaluev1.NewKeyValueDBClient(conn).GetValue(ctx, &keyvaluev1.GetValueRequest{Key: []byte("key")})
	if err != nil {
		t.Fatal(err)
	}

	if got.GetOutcome() != keyvaluev1.GetValueResponse_KEY_NOT_FOUND {
		t.Fatalf("got outcome %s, want KEY_NOT_FOUND", got.GetOutcome())
	}
}

// TestRecoverPanics checks that a handler's panic fails its request with an `Internal` error rather
// than crashing the server.
func TestRecoverPanics(t *testing.T) {
	cache := &Cache{Logger: zap.NewNop()}
	info := &grpc.UnaryServerInfo{FullMethod: "/service/Method"}

	_, err := cache.recoverPanics(context.Background(), nil, info, func(context.Context, any) (any, error) {
		panic("boom")
	})

	if status.Code(err) != codes.Internal {
		t.Fatalf("got %v, want an Internal error", err)
	}
}
