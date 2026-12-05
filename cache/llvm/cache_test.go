package llvm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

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
func serve(t *testing.T, s store.Store, logger *slog.Logger) *grpc.ClientConn {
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
	conn := serve(t, memory.NewStore(memory.Config{}), slog.New(slog.DiscardHandler))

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

// lockedBuffer is a buffer that's safe to write from the server's goroutines while the test reads it.
type lockedBuffer struct {
	mutex  sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	return b.buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	return b.buffer.String()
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
	logs := &lockedBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelError}))
	client := keyvaluev1.NewKeyValueDBClient(serve(t, panickingStore{}, logger))

	for range 2 {
		_, err := client.GetValue(ctx, &keyvaluev1.GetValueRequest{Key: []byte("key")}, grpc.WaitForReady(true))
		if status.Code(err) != codes.Unknown {
			t.Fatalf("got %v, want an Unknown error", err)
		}
	}

	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got error logs %q, want one for each panic", lines)
	}

	for _, line := range lines {
		var entry struct {
			Error string `json:"grpc.error"`
		}

		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(entry.Error, "panic caught: boom") || !strings.Contains(entry.Error, "goroutine") {
			t.Fatalf("got error log %s, want the panic and its stack", line)
		}
	}
}

// TestServeEmptiesTempDir checks that objects a client left in the temporary directory are removed
// when the cache starts.
func TestServeEmptiesTempDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "llvm")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "object-left"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "xcode.sock"))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	cache := &Cache{Logger: slog.New(slog.DiscardHandler), Store: memory.NewStore(memory.Config{}), TempDir: dir}
	if err := cache.Serve(ctx, listener); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dir, "object-left")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("got %v, want the object removed", err)
	}
}
