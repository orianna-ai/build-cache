package storage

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
)

// fakeS3 is just enough of S3's path-style API to store, read and delete objects.
type fakeS3 struct {
	mutex   sync.Mutex
	objects map[string][]byte
}

func (f *fakeS3) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	object, found := f.objects[request.URL.Path]

	switch request.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(request.Body)
		f.objects[request.URL.Path] = body

	case http.MethodDelete:
		delete(f.objects, request.URL.Path)
		writer.WriteHeader(http.StatusNoContent)

	case http.MethodGet, http.MethodHead:
		if !found {
			writer.WriteHeader(http.StatusNotFound)
			io.WriteString(writer, "<Error><Code>NoSuchKey</Code></Error>")
			return
		}

		writer.Header().Set("Content-Length", strconv.Itoa(len(object)))
		writer.Write(object)
	}
}

func newFakeS3(t *testing.T) (*S3, *fakeS3) {
	t.Setenv("AWS_ACCESS_KEY_ID", "access-key-id")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret-access-key")

	fake := &fakeS3{objects: map[string][]byte{}}

	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	client, err := NewS3Client(context.Background(), server.URL, "auto", 4)
	if err != nil {
		t.Fatal(err)
	}

	store := &S3{
		Bucket: "bucket",
		Client: client,
		Prefix: "owner/name",
	}

	return store, fake
}

// TestS3 checks that entries round-trip through S3 under the prefix, and that a missing entry is
// `ErrNotFound` rather than an error.
func TestS3(t *testing.T) {
	ctx := context.Background()
	store, fake := newFakeS3(t)

	if _, _, err := store.Get(ctx, "key"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v from get, want ErrNotFound", err)
	}

	if _, err := store.Stat(ctx, "key"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v from stat, want ErrNotFound", err)
	}

	// A plain reader can't be rewound, so this only works if the payload isn't signed.
	body := io.MultiReader(strings.NewReader("hello "), strings.NewReader("world"))
	if err := store.Put(ctx, "key", body, 11); err != nil {
		t.Fatal(err)
	}

	if _, found := fake.objects["/bucket/owner/name/key"]; !found {
		t.Fatalf("got objects %v, want /bucket/owner/name/key", fake.objects)
	}

	size, err := store.Stat(ctx, "key")
	if err != nil {
		t.Fatal(err)
	}

	if size != 11 {
		t.Fatalf("got size %d, want 11", size)
	}

	reader, size, err := store.Get(ctx, "key")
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

	if err := store.Delete(ctx, "key"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := store.Get(ctx, "key"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v from get after delete, want ErrNotFound", err)
	}
}

// TestNewS3ClientCapsConnectionsPerHost checks that the client's transport bounds its connections,
// which is what keeps a burst of requests from exhausting the process's threads on macOS.
func TestNewS3ClientCapsConnectionsPerHost(t *testing.T) {
	client, err := NewS3Client(context.Background(), "https://example.com", "auto", 7)
	if err != nil {
		t.Fatal(err)
	}

	httpClient, ok := client.Options().HTTPClient.(interface{ GetTransport() *http.Transport })
	if !ok {
		t.Fatalf("got http client %T, want one with a transport", client.Options().HTTPClient)
	}

	transport := httpClient.GetTransport()

	if transport.MaxConnsPerHost != 7 {
		t.Fatalf("got %d connections per host, want 7", transport.MaxConnsPerHost)
	}

	if !transport.ForceAttemptHTTP2 {
		t.Fatalf("got ForceAttemptHTTP2 false, want true")
	}
}
