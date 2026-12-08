package http

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orianna-ai/build-cache/store"
	"github.com/orianna-ai/build-cache/store/memory"
)

// TestCache runs the requests a ccache, Gradle, sccache or Turborepo build makes, in order, against
// one cache.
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
		{name: "sccache mkcol", method: "MKCOL", path: "/sccache/a/b/", wantStatus: http.StatusCreated},
		{
			name:       "sccache propfind directory",
			method:     "PROPFIND",
			path:       "/sccache/a/b/",
			wantStatus: http.StatusMultiStatus,
			wantBody:   "<D:href>/sccache/a/b/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype><D:getlastmodified>",
		},
		{name: "sccache propfind miss", method: "PROPFIND", path: "/sccache/a/b/cdef", wantStatus: http.StatusNotFound},
		{name: "sccache put", method: http.MethodPut, path: "/sccache/a/b/cdef", body: strings.NewReader("hello"), wantStatus: http.StatusOK},
		{
			name:       "sccache propfind entry",
			method:     "PROPFIND",
			path:       "/sccache/a/b/cdef",
			wantStatus: http.StatusMultiStatus,
			wantBody:   "<D:href>/sccache/a/b/cdef</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>5</D:getcontentlength><D:getlastmodified>",
		},
		{name: "sccache hit", method: http.MethodGet, path: "/sccache/a/b/cdef", wantStatus: http.StatusOK, wantBody: "hello"},
		{name: "other mkcol", method: "MKCOL", path: "/cache/ab/", wantStatus: http.StatusMethodNotAllowed},
		{name: "other propfind", method: "PROPFIND", path: "/cache/ab/", wantStatus: http.StatusMethodNotAllowed},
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

			if test.wantBody != "" && !strings.Contains(string(body), test.wantBody) {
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
