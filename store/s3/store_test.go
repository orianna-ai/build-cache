package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orianna-ai/build-cache/store"
)

// fakeS3 is just enough of S3's path-style API to store, read and delete objects, in one request
// or in parts, unless `If-None-Match: *` is sent and the object exists, and to read byte ranges of
// them, which it counts. It rejects its first `throttled` uploads, of objects or parts, with a 429,
// like R2 does under load.
type fakeS3 struct {
	mutex     sync.Mutex
	objects   map[string][]byte
	parts     map[string]map[int][]byte
	partsSent chan struct{}
	ranges    int
	throttled int
}

func (f *fakeS3) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)
	query := request.URL.Query()

	f.mutex.Lock()
	defer f.mutex.Unlock()

	object, found := f.objects[request.URL.Path]
	conditional := found && request.Header.Get("If-None-Match") == "*"

	switch {
	case request.Method == http.MethodPost && query.Has("uploadId") && conditional:
		writer.WriteHeader(http.StatusPreconditionFailed)
		_, _ = io.WriteString(writer, "<Error><Code>PreconditionFailed</Code></Error>")

	case request.Method == http.MethodPost && query.Has("uploads"):
		id := strconv.Itoa(len(f.parts))
		f.parts[id] = map[int][]byte{}
		_, _ = io.WriteString(writer, "<InitiateMultipartUploadResult><UploadId>"+id+"</UploadId></InitiateMultipartUploadResult>")

	case request.Method == http.MethodPost && query.Has("uploadId"):
		parts := f.parts[query.Get("uploadId")]

		var object []byte
		for number := 1; number <= len(parts); number++ {
			object = append(object, parts[number]...)
		}

		f.objects[request.URL.Path] = object
		delete(f.parts, query.Get("uploadId"))
		_, _ = io.WriteString(writer, `<CompleteMultipartUploadResult><ETag>"object"</ETag></CompleteMultipartUploadResult>`)

	case request.Method == http.MethodPut && f.throttled > 0:
		f.throttled--
		writer.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(writer, "<Error><Code>ServiceUnavailable</Code></Error>")

	case request.Method == http.MethodPut && !query.Has("uploadId") && conditional:
		writer.WriteHeader(http.StatusPreconditionFailed)
		_, _ = io.WriteString(writer, "<Error><Code>PreconditionFailed</Code></Error>")

	case request.Method == http.MethodPut && query.Has("uploadId"):
		number, _ := strconv.Atoi(query.Get("partNumber"))
		f.parts[query.Get("uploadId")][number] = body
		writer.Header().Set("ETag", strconv.Quote(strconv.Itoa(number)))

		if f.partsSent != nil {
			select {
			case f.partsSent <- struct{}{}:
			default:
			}
		}

	case request.Method == http.MethodPut:
		f.objects[request.URL.Path] = body

	case request.Method == http.MethodDelete && query.Has("uploadId"):
		delete(f.parts, query.Get("uploadId"))
		writer.WriteHeader(http.StatusNoContent)

	case request.Method == http.MethodDelete:
		delete(f.objects, request.URL.Path)
		writer.WriteHeader(http.StatusNoContent)

	case request.Method == http.MethodGet, request.Method == http.MethodHead:
		if !found {
			writer.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(writer, "<Error><Code>NoSuchKey</Code></Error>")
			return
		}

		var start, end int
		if _, err := fmt.Sscanf(request.Header.Get("Range"), "bytes=%d-%d", &start, &end); err == nil {
			end = min(end, len(object)-1)
			f.ranges++
			writer.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(object)))
			writer.Header().Set("Content-Length", strconv.Itoa(end-start+1))
			writer.WriteHeader(http.StatusPartialContent)
			_, _ = writer.Write(object[start : end+1])
			return
		}

		writer.Header().Set("Content-Length", strconv.Itoa(len(object)))
		_, _ = writer.Write(object)
	}
}

func newFakeS3(t *testing.T) (*Store, *fakeS3) {
	t.Setenv("AWS_ACCESS_KEY_ID", "access-key-id")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret-access-key")

	fake := &fakeS3{objects: map[string][]byte{}, parts: map[string]map[int][]byte{}}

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

// TestCreateKeepsExistingObjects checks that creating a key that already has an object keeps it,
// whether the body is sent in one request or in parts, and that a missing key is stored.
func TestCreateKeepsExistingObjects(t *testing.T) {
	sizes := map[string]int{"small": 5, "large": 20 << 20}

	for name, size := range sizes {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, fake := newFakeS3(t)
			fake.objects["/bucket/owner/name/key"] = []byte("saved")

			if err := s.Create(ctx, "key", bytes.NewReader(make([]byte, size)), -1); err != nil {
				t.Fatal(err)
			}

			if object := fake.objects["/bucket/owner/name/key"]; string(object) != "saved" {
				t.Fatalf("got %d bytes, want the saved object kept", len(object))
			}

			if err := s.Create(ctx, "other", bytes.NewReader(make([]byte, size)), -1); err != nil {
				t.Fatal(err)
			}

			if object := fake.objects["/bucket/owner/name/other"]; len(object) != size {
				t.Fatalf("got %d bytes, want %d", len(object), size)
			}
		})
	}
}

// TestCreateChecksThrottledUploads checks that an upload still throttled after the SDK's retries
// succeeds if the object is there, as it is when other clients were writing it, and fails if not.
func TestCreateChecksThrottledUploads(t *testing.T) {
	ctx := context.Background()
	s, fake := newFakeS3(t)
	fake.throttled = 100

	if err := s.Create(ctx, "key", strings.NewReader("hello"), 5); err == nil {
		t.Fatal("got no error for a throttled upload of a missing object")
	}

	fake.objects["/bucket/owner/name/key"] = []byte("hello")

	if err := s.Create(ctx, "key", strings.NewReader("hello"), 5); err != nil {
		t.Fatalf("got %v, want the stored object to count", err)
	}
}

// TestPutUploadsLargeStreamsInParts checks that a large body of unknown size is uploaded in parts
// while it's still being written, that a throttled part is retried, and that the parts make up the
// object.
func TestPutUploadsLargeStreamsInParts(t *testing.T) {
	s, fake := newFakeS3(t)
	fake.partsSent = make(chan struct{}, 1)
	fake.throttled = 1

	const threshold = 16 << 20

	want := bytes.Repeat([]byte("0123456789abcdef"), (threshold+(8<<20))/16)
	reader, writer := io.Pipe()
	t.Cleanup(func() { reader.Close() })

	done := make(chan error, 1)
	go func() {
		done <- s.Put(context.Background(), "key", reader, -1)
	}()

	wait := func(event <-chan error, failure string) {
		t.Helper()

		select {
		case err := <-event:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal(failure)
		}
	}

	write := func(data []byte) {
		t.Helper()

		written := make(chan error, 1)
		go func() {
			_, err := writer.Write(data)
			written <- err
		}()

		wait(written, "got the write blocked, want Put reading the body")
	}

	write(want[:threshold+1])

	select {
	case <-fake.partsSent:
	case <-time.After(10 * time.Second):
		t.Fatal("got no part uploaded while the body was still being written")
	}

	write(want[threshold+1:])
	writer.Close()

	wait(done, "got Put still running after the body ended")

	if got := fake.objects["/bucket/owner/name/key"]; !bytes.Equal(got, want) {
		t.Fatalf("got %d bytes, want the %d bytes written", len(got), len(want))
	}
}

// TestGetDownloadsLargeObjectsInRanges checks that a large object read through the S3 API is
// downloaded in byte ranges that make up the object.
func TestGetDownloadsLargeObjectsInRanges(t *testing.T) {
	s, fake := newFakeS3(t)

	want := bytes.Repeat([]byte("0123456789abcdef"), (20<<20)/16)
	fake.objects["/bucket/owner/name/key"] = want

	body, size, err := s.Get(context.Background(), "key")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()

	got, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, want) || size != int64(len(want)) {
		t.Fatalf("got %d bytes (size %d), want the %d bytes stored", len(got), size, len(want))
	}

	if fake.ranges < 2 {
		t.Fatalf("got %d range requests, want the object downloaded in several", fake.ranges)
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

	httpClient, ok := s.s3Client.Options().HTTPClient.(interface{ GetTransport() *http.Transport })
	if !ok {
		t.Fatalf("got http client %T, want one with a transport", s.s3Client.Options().HTTPClient)
	}

	transport := httpClient.GetTransport()

	if transport.MaxConnsPerHost != 7 {
		t.Fatalf("got %d connections per host, want 7", transport.MaxConnsPerHost)
	}

	if !transport.ForceAttemptHTTP2 {
		t.Fatalf("got ForceAttemptHTTP2 false, want true")
	}
}

// fakeReadEndpoint serves `objects` over plain HTTP, the way an R2 bucket's custom domain does, to
// requests whose `x-build-cache-key` header is `key`, and rejects the rest with a 403 like a WAF
// rule.
type fakeReadEndpoint struct {
	key      string
	objects  map[string][]byte
	requests int
}

func (f *fakeReadEndpoint) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	f.requests++

	if request.Header.Get("x-build-cache-key") != f.key {
		writer.WriteHeader(http.StatusForbidden)
		return
	}

	object, found := f.objects["/bucket"+request.URL.Path]
	if !found {
		writer.WriteHeader(http.StatusNotFound)
		return
	}

	writer.Header().Set("Content-Length", strconv.Itoa(len(object)))

	if request.Method == http.MethodGet {
		_, _ = writer.Write(object)
	}
}

func newFakeReadEndpoint(t *testing.T, key string) (*Store, *fakeS3, *fakeReadEndpoint) {
	t.Setenv("AWS_ACCESS_KEY_ID", "access-key-id")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret-access-key")

	fake := &fakeS3{objects: map[string][]byte{}, parts: map[string]map[int][]byte{}}
	read := &fakeReadEndpoint{key: key, objects: fake.objects}

	s3Server := httptest.NewServer(fake)
	t.Cleanup(s3Server.Close)

	readServer := httptest.NewServer(read)
	t.Cleanup(readServer.Close)

	s, err := NewStore(context.Background(), Config{
		Bucket:       "bucket",
		Endpoint:     s3Server.URL,
		Prefix:       "owner/name",
		ReadEndpoint: readServer.URL + "/",
		ReadHeaders:  map[string]string{"x-build-cache-key": "secret"},
		Region:       "auto",
	})
	if err != nil {
		t.Fatal(err)
	}

	return s, fake, read
}

// TestReadEndpoint checks that reads go to the read endpoint with the read headers, and that its
// misses are misses.
func TestReadEndpoint(t *testing.T) {
	ctx := context.Background()
	s, fake, read := newFakeReadEndpoint(t, "secret")

	if _, _, err := s.Get(ctx, "key"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got %v from get, want store.ErrNotFound", err)
	}

	fake.objects["/bucket/owner/name/key"] = []byte("hello world")

	size, err := s.Stat(ctx, "key")
	if err != nil || size != 11 {
		t.Fatalf("got %d, %v from stat, want 11", size, err)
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

	if read.requests != 3 {
		t.Fatalf("got %d requests to the read endpoint, want 3", read.requests)
	}
}

// TestReadEndpointFallsBack checks that a read the read endpoint rejects is read from the S3 API.
func TestReadEndpointFallsBack(t *testing.T) {
	ctx := context.Background()
	s, fake, read := newFakeReadEndpoint(t, "another-key")

	fake.objects["/bucket/owner/name/key"] = []byte("hello world")

	size, err := s.Stat(ctx, "key")
	if err != nil || size != 11 {
		t.Fatalf("got %d, %v from stat, want 11", size, err)
	}

	reader, _, err := s.Get(ctx, "key")
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(data, []byte("hello world")) {
		t.Fatalf("got %q, want %q", data, "hello world")
	}

	if read.requests != 2 {
		t.Fatalf("got %d requests to the read endpoint, want 2", read.requests)
	}
}
