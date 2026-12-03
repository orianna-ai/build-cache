package llvm

import (
	"context"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	casv1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/cas/v1"
	keyvaluev1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/keyvalue/v1"
	"github.com/orianna-ai/build-cache/store"
	"github.com/orianna-ai/build-cache/store/memory"
)

// serve serves a cache backed by `s` and logging to `logger` on a socket, the way Xcode reaches it,
// and connects to it.
func serve(t *testing.T, s store.Store, logger *zap.Logger) *grpc.ClientConn {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	path := filepath.Join(t.TempDir(), "xcode.sock")

	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}

	cache := &Cache{Logger: logger, Store: s}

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
	conn := serve(t, memory.NewStore(memory.Config{}), zap.NewNop())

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

// TestServeRecoversPanics checks that a request whose handler panics fails and is logged with its
// stack, and that the server keeps answering requests after it.
func TestServeRecoversPanics(t *testing.T) {
	ctx := context.Background()
	core, logs := observer.New(zapcore.ErrorLevel)
	client := keyvaluev1.NewKeyValueDBClient(serve(t, panickingStore{}, zap.New(core)))

	for range 2 {
		_, err := client.GetValue(ctx, &keyvaluev1.GetValueRequest{Key: []byte("key")}, grpc.WaitForReady(true))
		if status.Code(err) != codes.Unknown {
			t.Fatalf("got %v, want an Unknown error", err)
		}
	}

	for _, entry := range logs.All() {
		if !strings.Contains(fmt.Sprint(entry.ContextMap()["grpc.error"]), "panic caught: boom") {
			t.Fatalf("got log %q with %v, want the panic and its stack", entry.Message, entry.ContextMap())
		}
	}

	if logs.Len() != 2 {
		t.Fatalf("got %d error logs, want one for each panic", logs.Len())
	}
}
