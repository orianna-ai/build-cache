package s3

import (
	"bytes"
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"golang.org/x/sync/errgroup"

	"github.com/orianna-ai/build-cache/store"
)

// fakeS3 is a gofakes3 server with a bucket called `bucket`. It counts byte-range reads, and
// rejects its first `throttled` uploads, of objects or parts, with a 429, like R2 does under load.
type fakeS3 struct {
	backend    *s3mem.Backend
	server     http.Handler
	mutex      sync.Mutex
	partsSent  chan struct{}
	ranges     int
	throttled  int
	onThrottle func(key string)
	onPut      func()
}

func (f *fakeS3) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	key := strings.TrimPrefix(request.URL.Path, "/bucket/")

	f.mutex.Lock()
	throttle := request.Method == http.MethodPut && f.throttled > 0
	switch {
	case throttle:
		f.throttled--
	case request.Method == http.MethodGet && request.Header.Get("Range") != "":
		f.ranges++
	}
	f.mutex.Unlock()

	if throttle {
		_, _ = io.Copy(io.Discard, request.Body)

		if f.onThrottle != nil {
			f.onThrottle(key)
		}

		writer.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(writer, "<Error><Code>ServiceUnavailable</Code></Error>")

		return
	}

	if request.Method == http.MethodPut && f.onPut != nil {
		f.onPut()
	}

	f.server.ServeHTTP(writer, request)

	if request.Method == http.MethodPut && request.URL.Query().Has("uploadId") && f.partsSent != nil {
		select {
		case f.partsSent <- struct{}{}:
		default:
		}
	}
}

// put stores `data` at `key` in the bucket, as another client would.
func (f *fakeS3) put(t *testing.T, key string, data []byte) {
	t.Helper()

	if _, err := f.backend.PutObject("bucket", key, nil, bytes.NewReader(data), int64(len(data)), nil); err != nil {
		t.Fatal(err)
	}
}

// object returns the object at `key` in the bucket, or false if there's none.
func (f *fakeS3) object(key string) ([]byte, bool) {
	object, err := f.backend.GetObject("bucket", key, nil)
	if err != nil {
		return nil, false
	}
	defer object.Contents.Close()

	data, err := io.ReadAll(object.Contents)

	return data, err == nil
}

func newFake(t *testing.T) *fakeS3 {
	t.Setenv("AWS_ACCESS_KEY_ID", "access-key-id")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret-access-key")

	backend := s3mem.New()
	if err := backend.CreateBucket("bucket"); err != nil {
		t.Fatal(err)
	}

	return &fakeS3{backend: backend, server: gofakes3.New(backend).Server()}
}

func newFakeS3(t *testing.T) (*Store, *fakeS3) {
	fake := newFake(t)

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

	if _, found := fake.object("owner/name/key"); !found {
		t.Fatal("got no object at owner/name/key")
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
}

// TestList checks that List yields the keys under its prefix, without the store's own prefix.
// Neither a prefix ending in a slash nor the store's prefix may match keys that only share their
// start.
func TestList(t *testing.T) {
	ctx := context.Background()
	s, fake := newFakeS3(t)

	fake.put(t, "owner/name-2/run/a", []byte("other"))

	before := time.Now().Truncate(time.Second)

	keys := []string{"http/a", "run/a", "run/b", "run/c", "runner"}
	for _, key := range keys {
		if err := s.Put(ctx, key, strings.NewReader(key), int64(len(key))); err != nil {
			t.Fatal(err)
		}
	}

	for prefix, want := range map[string][]string{
		"run/": {"run/a", "run/b", "run/c"},
		"run":  {"run/a", "run/b", "run/c", "runner"},
		"":     keys,
		"none": nil,
	} {
		var got []string
		for entry, err := range s.List(ctx, prefix) {
			if err != nil {
				t.Fatal(err)
			}

			if entry.Modified.Before(before) {
				t.Fatalf("got %s modified at %v, before it was put at %v", entry.Key, entry.Modified, before)
			}

			got = append(got, entry.Key)
		}

		slices.Sort(got)

		if !slices.Equal(got, want) {
			t.Fatalf("got %q listing %q, want %q", got, prefix, want)
		}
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

			if got, _ := fake.object("owner/name/key"); string(got) != "hello world" {
				t.Fatalf("got %q, want %q", got, "hello world")
			}
		})
	}
}

// TestPutKeepsExistingObjects checks that Put skips keys that exist and stores ones that don't.
func TestPutKeepsExistingObjects(t *testing.T) {
	sizes := map[string]int{"small": 5, "large": 20 << 20}

	for name, size := range sizes {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, fake := newFakeS3(t)
			fake.put(t, "owner/name/key", []byte("saved"))

			if err := s.Put(ctx, "key", bytes.NewReader(make([]byte, size)), -1); err != nil {
				t.Fatal(err)
			}

			if object, _ := fake.object("owner/name/key"); string(object) != "saved" {
				t.Fatalf("got %d bytes, want the saved object kept", len(object))
			}

			if err := s.Put(ctx, "other", bytes.NewReader(make([]byte, size)), -1); err != nil {
				t.Fatal(err)
			}

			if object, _ := fake.object("owner/name/other"); len(object) != size {
				t.Fatalf("got %d bytes, want %d", len(object), size)
			}
		})
	}
}

// TestPutChecksThrottledUploads checks that a throttled Put succeeds only if the object exists.
func TestPutChecksThrottledUploads(t *testing.T) {
	ctx := context.Background()
	s, fake := newFakeS3(t)
	fake.throttled = 100

	if err := s.Put(ctx, "missing", strings.NewReader("hello"), 5); err == nil {
		t.Fatal("got no error for a throttled upload no one else stored")
	}

	fake.onThrottle = func(key string) {
		if key == "owner/name/key" {
			fake.put(t, key, []byte("hello"))
		}
	}

	if err := s.Put(ctx, "key", strings.NewReader("hello"), 5); err != nil {
		t.Fatalf("got %v, want the object another client stored to count", err)
	}
}

// TestPutSharesConcurrentUploads checks that concurrent Puts of one key upload it once.
func TestPutSharesConcurrentUploads(t *testing.T) {
	s, fake := newFakeS3(t)

	var puts atomic.Int32
	fake.onPut = func() {
		puts.Add(1)
		time.Sleep(100 * time.Millisecond)
	}

	var group errgroup.Group
	for range 10 {
		group.Go(func() error {
			return s.Put(context.Background(), "key", strings.NewReader("hello"), 5)
		})
	}

	if err := group.Wait(); err != nil {
		t.Fatal(err)
	}

	if got := puts.Load(); got != 1 {
		t.Fatalf("got %d uploads, want 1", got)
	}
}

// TestPutStopsWaitingWhenCanceled checks that a Put waiting on another Put's upload of its key
// returns when its context is canceled, while the upload carries on.
func TestPutStopsWaitingWhenCanceled(t *testing.T) {
	s, fake := newFakeS3(t)

	uploading := make(chan struct{})
	release := make(chan struct{})
	fake.onPut = func() {
		close(uploading)
		<-release
	}

	uploaded := make(chan error, 1)
	go func() {
		uploaded <- s.Put(context.Background(), "key", strings.NewReader("hello"), 5)
	}()

	<-uploading

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := s.Put(ctx, "key", strings.NewReader("hello"), 5); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}

	close(release)

	if err := <-uploaded; err != nil {
		t.Fatal(err)
	}
}

// TestPutRetriesFailedUploads checks that a Put waiting on another Put's upload of its key uploads
// its own body if that upload fails.
func TestPutRetriesFailedUploads(t *testing.T) {
	s, fake := newFakeS3(t)

	uploading := make(chan struct{})
	fake.onPut = func() {
		select {
		case <-uploading:
		default:
			close(uploading)
			time.Sleep(100 * time.Millisecond)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	canceled := make(chan error, 1)
	go func() {
		canceled <- s.Put(ctx, "key", strings.NewReader("first"), 5)
	}()

	<-uploading

	waited := make(chan error, 1)
	go func() {
		waited <- s.Put(context.Background(), "key", strings.NewReader("hello"), 5)
	}()

	time.Sleep(10 * time.Millisecond)
	cancel()

	if err := <-canceled; err == nil {
		t.Fatal("got no error from the canceled upload")
	}

	if err := <-waited; err != nil {
		t.Fatalf("got %v, want the waiting Put to upload its own body", err)
	}

	if got, _ := fake.object("owner/name/key"); string(got) != "hello" {
		t.Fatalf("got %q, want %q", got, "hello")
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

	if got, _ := fake.object("owner/name/key"); !bytes.Equal(got, want) {
		t.Fatalf("got %d bytes, want the %d bytes written", len(got), len(want))
	}
}

// TestGetDownloadsLargeObjectsInRanges checks that a large object read through the S3 API is
// downloaded in byte ranges that make up the object.
func TestGetDownloadsLargeObjectsInRanges(t *testing.T) {
	s, fake := newFakeS3(t)

	want := bytes.Repeat([]byte("0123456789abcdef"), (20<<20)/16)
	fake.put(t, "owner/name/key", want)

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

// fakeReadEndpoint serves the bucket over plain HTTP, the way an R2 bucket's custom domain does, to
// requests whose `x-build-cache-key` header is `key`, and rejects the rest with a 403 like a WAF
// rule.
type fakeReadEndpoint struct {
	key string
	// afterFirst, if set, is called once the object for the first request has been read.
	afterFirst func()
	s3         *fakeS3
	mutex      sync.Mutex
	requests   int
	ranges     int
}

func (f *fakeReadEndpoint) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	f.mutex.Lock()
	f.requests++
	if request.Header.Get("Range") != "" {
		f.ranges++
	}
	f.mutex.Unlock()

	if request.Header.Get("x-build-cache-key") != f.key {
		writer.WriteHeader(http.StatusForbidden)
		return
	}

	object, found := f.s3.object(strings.TrimPrefix(request.URL.Path, "/"))
	if !found {
		writer.WriteHeader(http.StatusNotFound)
		return
	}

	// Like Cloudflare, this ignores If-Match, and gives the ETag the S3 API does.
	request.Header.Del("If-Match")

	f.mutex.Lock()
	afterFirst := f.afterFirst
	f.afterFirst = nil
	f.mutex.Unlock()

	if afterFirst != nil {
		afterFirst()
	}

	writer.Header().Set("ETag", fmt.Sprintf("%q", fmt.Sprintf("%x", md5.Sum(object))))
	http.ServeContent(writer, request, "", time.Time{}, bytes.NewReader(object))
}

func newFakeReadEndpoint(t *testing.T, key string, configure ...func(*Config)) (*Store, *fakeS3, *fakeReadEndpoint) {
	fake := newFake(t)
	read := &fakeReadEndpoint{key: key, s3: fake}

	s3Server := httptest.NewServer(fake)
	t.Cleanup(s3Server.Close)

	readServer := httptest.NewServer(read)
	t.Cleanup(readServer.Close)

	config := Config{
		Bucket:       "bucket",
		Endpoint:     s3Server.URL,
		Prefix:       "owner/name",
		ReadEndpoint: readServer.URL + "/",
		ReadHeaders:  map[string]string{"x-build-cache-key": "secret"},
		Region:       "auto",
	}
	for _, f := range configure {
		f(&config)
	}

	s, err := NewStore(context.Background(), config)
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

	fake.put(t, "owner/name/key", []byte("hello world"))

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

// TestReadEndpointReadsTheRestOfLargeObjects checks that an object larger than `readPartSize` is
// read from the read endpoint in two requests: its first bytes, then the rest.
func TestReadEndpointReadsTheRestOfLargeObjects(t *testing.T) {
	s, fake, read := newFakeReadEndpoint(t, "secret")

	defer func(size int64) { readPartSize = size }(readPartSize)
	readPartSize = 1 << 20

	want := append(bytes.Repeat([]byte("0123456789abcdef"), (20<<20)/16), "tail"...)
	fake.put(t, "owner/name/key", want)

	got, size := readAll(t, s)

	if !bytes.Equal(got, want) || size != int64(len(want)) {
		t.Fatalf("got %d bytes (size %d), want the %d bytes stored", len(got), size, len(want))
	}

	if read.ranges != 2 || fake.ranges != 0 {
		t.Fatalf("got %d range requests to the read endpoint and %d to S3, want 2 and 0", read.ranges, fake.ranges)
	}
}

// TestReadEndpointReadsTheRestOverOneConnection checks that the rest of a large object is read
// when the read endpoint allows one HTTP/1.1 connection, which the first part's request holds.
func TestReadEndpointReadsTheRestOverOneConnection(t *testing.T) {
	s, fake, read := newFakeReadEndpoint(t, "secret", func(config *Config) { config.MaxConnections = 1 })

	defer func(size int64) { readPartSize = size }(readPartSize)
	readPartSize = 1 << 20

	want := bytes.Repeat([]byte("0123456789abcdef"), (4<<20)/16)
	fake.put(t, "owner/name/key", want)

	done := make(chan struct{})
	var got []byte
	go func() {
		defer close(done)
		got, _ = readAll(t, s)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the read is waiting for a connection its own first part holds")
	}

	if !bytes.Equal(got, want) || read.ranges != 2 {
		t.Fatalf("got %d bytes over %d range requests, want the %d bytes stored over 2", len(got), read.ranges, len(want))
	}
}

// TestReadEndpointReadsUncachedObjectsFromS3 checks that the rest of an object too large for
// Cloudflare's cache is read from the S3 API in several byte ranges.
func TestReadEndpointReadsUncachedObjectsFromS3(t *testing.T) {
	s, fake, read := newFakeReadEndpoint(t, "secret")

	defer func(size int64) { readPartSize = size }(readPartSize)
	readPartSize = 1 << 20

	defer func(size int64) { maxCachedSize = size }(maxCachedSize)
	maxCachedSize = 4 << 20

	want := append(bytes.Repeat([]byte("0123456789abcdef"), (20<<20)/16), "tail"...)
	fake.put(t, "owner/name/key", want)

	got, size := readAll(t, s)

	if !bytes.Equal(got, want) || size != int64(len(want)) {
		t.Fatalf("got %d bytes (size %d), want the %d bytes stored", len(got), size, len(want))
	}

	if read.ranges != 1 || fake.ranges < 2 {
		t.Fatalf("got %d range requests to the read endpoint and %d to S3, want 1 and several", read.ranges, fake.ranges)
	}
}

// TestReadEndpointRereadsChangedObjects checks that a large object replaced between the requests
// for its first bytes and its rest is read again in full rather than mixing the two objects' bytes,
// whichever way its rest is read.
func TestReadEndpointRereadsChangedObjects(t *testing.T) {
	for _, cached := range []bool{true, false} {
		t.Run(fmt.Sprintf("cached=%t", cached), func(t *testing.T) {
			s, fake, read := newFakeReadEndpoint(t, "secret")

			defer func(size int64) { readPartSize = size }(readPartSize)
			readPartSize = 256 << 10

			if !cached {
				defer func(size int64) { maxCachedSize = size }(maxCachedSize)
				maxCachedSize = 1 << 20
			}

			fake.put(t, "owner/name/key", bytes.Repeat([]byte("a"), 10<<20))

			want := bytes.Repeat([]byte("b"), 10<<20)
			read.afterFirst = func() { fake.put(t, "owner/name/key", want) }

			got, _ := readAll(t, s)

			if !bytes.Equal(got, want) {
				t.Fatalf("got %d bytes that aren't the replacement object's", len(got))
			}
		})
	}
}

// readAll reads the object at `key` from `s`.
func readAll(t *testing.T, s *Store) ([]byte, int64) {
	t.Helper()

	body, size, err := s.Get(context.Background(), "key")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()

	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}

	return data, size
}

// TestReadEndpointReadsEmptyObjects checks that an empty object, whose first range can't be
// satisfied, reads as empty.
func TestReadEndpointReadsEmptyObjects(t *testing.T) {
	s, fake, _ := newFakeReadEndpoint(t, "secret")

	fake.put(t, "owner/name/key", nil)

	body, size, err := s.Get(context.Background(), "key")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()

	got, err := io.ReadAll(body)
	if err != nil || len(got) != 0 || size != 0 {
		t.Fatalf("got %d bytes (size %d), %v, want an empty object", len(got), size, err)
	}
}

// TestReadEndpointFallsBack checks that a read the read endpoint rejects is read from the S3 API.
func TestReadEndpointFallsBack(t *testing.T) {
	ctx := context.Background()
	s, fake, read := newFakeReadEndpoint(t, "another-key")

	fake.put(t, "owner/name/key", []byte("hello world"))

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

// TestDrainingBodyReadsTheRestOnClose checks that closing a body read only partway reads the rest
// first, so an HTTP/2 stream finishes rather than being cancelled.
func TestDrainingBodyReadsTheRestOnClose(t *testing.T) {
	remaining := strings.NewReader("the rest of the body")
	body := drainingBody{io.NopCloser(remaining)}

	if err := body.Close(); err != nil {
		t.Fatal(err)
	}

	if remaining.Len() != 0 {
		t.Fatalf("got %d bytes unread, want 0", remaining.Len())
	}
}
