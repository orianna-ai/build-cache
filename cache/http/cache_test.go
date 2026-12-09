package http

import (
	"context"
	"errors"
	"io"
	"iter"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orianna-ai/build-cache/store"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestCache runs the requests a ccache, Gradle or Turborepo build makes, in order, against one cache.
func TestCache(t *testing.T) {
	server := httptest.NewServer(&Cache{
		Logger: slog.New(slog.DiscardHandler),
		Store:  memory.NewStore(memory.Config{}),
	})
	defer server.Close()

	tests := []struct {
		name       string
		method     string
		path       string
		body       io.Reader
		wantStatus int
		wantBody   string
	}{
		{name: "miss", method: http.MethodGet, path: "/cache/ab/cdef", wantStatus: http.StatusNotFound},
		{name: "head miss", method: http.MethodHead, path: "/cache/ab/cdef", wantStatus: http.StatusNotFound},
		{name: "put", method: http.MethodPut, path: "/cache/ab/cdef", body: strings.NewReader("hello"), wantStatus: http.StatusOK},
		{name: "hit", method: http.MethodGet, path: "/cache/ab/cdef", wantStatus: http.StatusOK, wantBody: "hello"},
		{name: "head hit", method: http.MethodHead, path: "/cache/ab/cdef", wantStatus: http.StatusOK},
		{name: "cleaned", method: http.MethodGet, path: "/cache/ab/../ab/cdef", wantStatus: http.StatusOK, wantBody: "hello"},
		{name: "chunked put", method: http.MethodPut, path: "/chunked", body: io.MultiReader(strings.NewReader("hi")), wantStatus: http.StatusOK},
		{name: "chunked hit", method: http.MethodGet, path: "/chunked", wantStatus: http.StatusOK, wantBody: "hi"},
		{name: "delete", method: http.MethodDelete, path: "/cache/ab/cdef", wantStatus: http.StatusOK},
		{name: "deleted", method: http.MethodGet, path: "/cache/ab/cdef", wantStatus: http.StatusNotFound},
		{name: "post", method: http.MethodPost, path: "/cache/ab/cdef", wantStatus: http.StatusMethodNotAllowed},
		{name: "turborepo status", method: http.MethodGet, path: "/turbo/v8/artifacts/status", wantStatus: http.StatusOK, wantBody: `{"status":"enabled"}`},
		{name: "other status", method: http.MethodGet, path: "/gradle/v8/artifacts/status", wantStatus: http.StatusNotFound},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request, err := http.NewRequest(test.method, server.URL+test.path, test.body)
			if err != nil {
				t.Fatal(err)
			}

			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()

			if response.StatusCode != test.wantStatus {
				t.Fatalf("got status %d, want %d", response.StatusCode, test.wantStatus)
			}

			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}

			if test.wantBody != "" && string(body) != test.wantBody {
				t.Fatalf("got body %q, want %q", body, test.wantBody)
			}
		})
	}
}

// keepingStore is a store that already has every entry, so its Put doesn't read the body.
type keepingStore struct {
	store.Store
}

func (keepingStore) Put(context.Context, string, io.Reader, int64) error {
	return nil
}

// TestRestorePrefix checks that a read with no entry at its path falls back to the entry stored
// most recently under each `restore-prefix` in turn, or the last key among those stored at once,
// and names the entry it read.
func TestRestorePrefix(t *testing.T) {
	s := memory.NewStore(memory.Config{Entries: map[string][]byte{
		"http/run/snapshot-ios-20261208": []byte("old"),
		"http/run/snapshot-ios-20261209": []byte("new"),
		"http/run/snapshot-iosx-2026":    []byte("other"),
		"http/run/app-1":                 []byte("app"),
	}})

	if err := s.Put(context.Background(), "http/run/snapshot-ios-0-latest", strings.NewReader("latest"), 6); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(&Cache{Logger: slog.New(slog.DiscardHandler), Store: s})
	defer server.Close()

	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantKey    string
		wantBody   string
	}{
		{
			name:       "exact",
			method:     http.MethodGet,
			path:       "/run/snapshot-ios-20261208?restore-prefix=/run/snapshot-ios-",
			wantStatus: http.StatusOK,
			wantKey:    "/run/snapshot-ios-20261208",
			wantBody:   "old",
		},
		{
			name:       "newest",
			method:     http.MethodGet,
			path:       "/run/snapshot-ios-20261210?restore-prefix=/run/snapshot-ios-",
			wantStatus: http.StatusOK,
			wantKey:    "/run/snapshot-ios-0-latest",
			wantBody:   "latest",
		},
		{
			name:       "stored at once",
			method:     http.MethodGet,
			path:       "/run/snapshot-ios-20261210?restore-prefix=/run/snapshot-ios-2026",
			wantStatus: http.StatusOK,
			wantKey:    "/run/snapshot-ios-20261209",
			wantBody:   "new",
		},
		{
			name:       "head",
			method:     http.MethodHead,
			path:       "/run/snapshot-ios-20261210?restore-prefix=/run/snapshot-ios-",
			wantStatus: http.StatusOK,
			wantKey:    "/run/snapshot-ios-0-latest",
		},
		{
			name:       "next prefix",
			method:     http.MethodGet,
			path:       "/run/x?restore-prefix=/run/none-&restore-prefix=/run/app-",
			wantStatus: http.StatusOK,
			wantKey:    "/run/app-1",
			wantBody:   "app",
		},
		{
			name:       "no prefix",
			method:     http.MethodGet,
			path:       "/run/x",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "no match",
			method:     http.MethodGet,
			path:       "/run/x?restore-prefix=/run/none-",
			wantStatus: http.StatusNotFound,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request, err := http.NewRequest(test.method, server.URL+test.path, nil)
			if err != nil {
				t.Fatal(err)
			}

			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()

			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}

			if response.StatusCode != test.wantStatus {
				t.Fatalf("got status %d, want %d", response.StatusCode, test.wantStatus)
			}

			if test.wantStatus != http.StatusOK {
				return
			}

			if key := response.Header.Get("Build-Cache-Key"); key != test.wantKey {
				t.Fatalf("got key %q, want %q", key, test.wantKey)
			}

			if string(body) != test.wantBody {
				t.Fatalf("got body %q, want %q", body, test.wantBody)
			}
		})
	}
}

// TestPutReadsSkippedBody checks that a put the store skips still reads the whole request body.
func TestPutReadsSkippedBody(t *testing.T) {
	cache := &Cache{Logger: slog.New(slog.DiscardHandler), Store: keepingStore{}}
	body := strings.NewReader(strings.Repeat("x", 1<<20))

	recorder := httptest.NewRecorder()
	cache.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/cache/ab/cdef", body))

	if recorder.Code != http.StatusOK || body.Len() != 0 {
		t.Fatalf("got status %d with %d bytes unread, want 200 with the body read", recorder.Code, body.Len())
	}
}

// failingStore is a store that can't be reached.
type failingStore struct{}

func (failingStore) Delete(context.Context, string) error { return errUnreachable }

func (failingStore) Get(context.Context, string) (io.ReadCloser, int64, error) {
	return nil, 0, errUnreachable
}

func (failingStore) List(context.Context, string) iter.Seq2[store.Entry, error] {
	return func(yield func(store.Entry, error) bool) { yield(store.Entry{}, errUnreachable) }
}

func (failingStore) Put(context.Context, string, io.Reader, int64) error { return errUnreachable }

func (failingStore) Stat(context.Context, string) (int64, error) { return 0, errUnreachable }

var errUnreachable = errors.New("unreachable")

// TestStoreErrors checks that a read the store fails is a miss, a write it fails is accepted only
// for Nx, and a delete still reports the error.
func TestStoreErrors(t *testing.T) {
	cache := &Cache{Logger: slog.New(slog.DiscardHandler), Store: failingStore{}}

	for method, want := range map[string]int{
		http.MethodGet:    http.StatusNotFound,
		http.MethodHead:   http.StatusNotFound,
		http.MethodPut:    http.StatusOK,
		http.MethodDelete: http.StatusBadGateway,
	} {
		recorder := httptest.NewRecorder()
		cache.ServeHTTP(recorder, httptest.NewRequest(method, "/nx/v1/cache/123", strings.NewReader("x")))

		if recorder.Code != want {
			t.Errorf("%s: got status %d, want %d", method, recorder.Code, want)
		}
	}

	recorder := httptest.NewRecorder()
	cache.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/bazel/cas/123", strings.NewReader("x")))

	if recorder.Code != http.StatusBadGateway {
		t.Errorf("PUT: got status %d, want %d", recorder.Code, http.StatusBadGateway)
	}
}
