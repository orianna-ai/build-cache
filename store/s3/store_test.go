package s3

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/orianna-ai/build-cache/store"
)

// fakeS3 is just enough of S3's path-style API to store, read and delete objects. It rejects its
// first `throttled` uploads with a 429, like R2 does under load.
type fakeS3 struct {
	mutex     sync.Mutex
	objects   map[string][]byte
	throttled int
}

func (f *fakeS3) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	object, found := f.objects[request.URL.Path]

	switch request.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(request.Body)

		if f.throttled > 0 {
			f.throttled--
			writer.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(writer, "<Error><Code>ServiceUnavailable</Code></Error>")
			return
		}

		f.objects[request.URL.Path] = body

	case http.MethodDelete:
		delete(f.objects, request.URL.Path)
		writer.WriteHeader(http.StatusNoContent)

	case http.MethodGet, http.MethodHead:
		if !found {
			writer.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(writer, "<Error><Code>NoSuchKey</Code></Error>")
			return
		}

		writer.Header().Set("Content-Length", strconv.Itoa(len(object)))
		_, _ = writer.Write(object)
	}
}

func newFakeS3(t *testing.T) (*Store, *fakeS3) {
	t.Setenv("AWS_ACCESS_KEY_ID", "access-key-id")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret-access-key")

	fake := &fakeS3{objects: map[string][]byte{}}

	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	s, err := NewStore(context.Background(), Config{
		Bucket:   "bucket",
		Endpoint: server.URL,
		Prefix:   "owner/name",
		Region:   "auto",
	})
	if err != nil {
		t.Fatal(err)
	}

	return s, fake
}

// TestStore checks that entries round-trip through S3 under the prefix, and that a missing entry is
// `ErrNotFound` rather than an error.
func TestStore(t *testing.T) {
	ctx := context.Background()
	s, fake := newFakeS3(t)

	if _, _, err := s.Get(ctx, "key"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got %v from get, want store.ErrNotFound", err)
	}

	if _, err := s.Stat(ctx, "key"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got %v from stat, want store.ErrNotFound", err)
	}

	body := io.MultiReader(strings.NewReader("hello "), strings.NewReader("world"))
	if err := s.Put(ctx, "key", body, 11); err != nil {
		t.Fatal(err)
	}

	if _, found := fake.objects["/bucket/owner/name/key"]; !found {
		t.Fatalf("got objects %v, want /bucket/owner/name/key", fake.objects)
	}

	size, err := s.Stat(ctx, "key")
	if err != nil {
		t.Fatal(err)
	}

	if size != 11 {
		t.Fatalf("got size %d, want 11", size)
	}

	reader, size, err := s.Get(ctx, "key")
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(data, []byte("hello world")) || size != 11 {
		t.Fatalf("got %q (%d bytes), want %q", data, size, "hello world")
	}

	if err := s.Delete(ctx, "key"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.Get(ctx, "key"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got %v from get after delete, want store.ErrNotFound", err)
	}
}

// TestPutRetriesThrottledUploads checks that an upload R2 rejects with a 429 is retried, which
// needs a body the SDK can rewind, whether or not the caller's body could be.
func TestPutRetriesThrottledUploads(t *testing.T) {
	bodies := map[string]func() io.Reader{
		"rewindable": func() io.Reader { return strings.NewReader("hello world") },
		"stream": func() io.Reader {
			return io.MultiReader(strings.NewReader("hello "), strings.NewReader("world"))
		},
	}

	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			s, fake := newFakeS3(t)
			fake.throttled = 1

			if err := s.Put(context.Background(), "key", body(), 11); err != nil {
				t.Fatal(err)
			}

			if got := string(fake.objects["/bucket/owner/name/key"]); got != "hello world" {
				t.Fatalf("got %q, want %q", got, "hello world")
			}
		})
	}
}

// TestNewStoreCapsConnectionsPerHost checks that the store's client's transport bounds its connections,
// which is what keeps a burst of requests from exhausting the process's threads on macOS.
func TestNewStoreCapsConnectionsPerHost(t *testing.T) {
	s, err := NewStore(context.Background(), Config{
		Bucket:         "bucket",
		Endpoint:       "https://example.com",
		MaxConnections: 7,
		Region:         "auto",
	})
	if err != nil {
		t.Fatal(err)
	}

	httpClient, ok := s.Client.Options().HTTPClient.(interface{ GetTransport() *http.Transport })
	if !ok {
		t.Fatalf("got http client %T, want one with a transport", s.Client.Options().HTTPClient)
	}

	transport := httpClient.GetTransport()

	if transport.MaxConnsPerHost != 7 {
		t.Fatalf("got %d connections per host, want 7", transport.MaxConnsPerHost)
	}

	if !transport.ForceAttemptHTTP2 {
		t.Fatalf("got ForceAttemptHTTP2 false, want true")
	}
}
