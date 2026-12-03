package llvm

import (
	"context"
	"io"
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
	"github.com/orianna-ai/build-cache/store"
	"github.com/orianna-ai/build-cache/store/memory"
)

// serve serves a cache backed by `s` on a socket, the way Xcode reaches it, and connects to it.
func serve(t *testing.T, s store.Store) *grpc.ClientConn {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	path := filepath.Join(t.TempDir(), "xcode.sock")

	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}

	cache := &Cache{Logger: zap.NewNop(), Store: s}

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

	t.Cleanup(func() { conn.Close() })

	return conn
}

// TestServe checks that both of Xcode's services answer on the socket.
func TestServe(t *testing.T) {
	ctx := context.Background()
	conn := serve(t, memory.NewStore(memory.Config{}))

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

// panickingStore panics on every `Get`.
type panickingStore struct {
	store.Store
}

func (panickingStore) Get(context.Context, string) (io.ReadCloser, int64, error) {
	panic("boom")
}

// TestServeRecoversPanics checks that a request whose handler panics fails with an `Internal` error,
// and that the server keeps answering requests after it.
func TestServeRecoversPanics(t *testing.T) {
	ctx := context.Background()
	client := keyvaluev1.NewKeyValueDBClient(serve(t, panickingStore{}))

	for range 2 {
		_, err := client.GetValue(ctx, &keyvaluev1.GetValueRequest{Key: []byte("key")}, grpc.WaitForReady(true))
		if status.Code(err) != codes.Internal {
			t.Fatalf("got %v, want an Internal error", err)
		}
	}
}
