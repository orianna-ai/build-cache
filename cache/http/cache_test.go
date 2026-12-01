package http

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/orianna-ai/build-cache/store/memory"
)

// TestCache runs the requests a ccache or Gradle build makes, in order, against one cache.
func TestCache(t *testing.T) {
	server := httptest.NewServer(&Cache{
		Logger: zap.NewNop(),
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

// TestCacheStoreError checks that a store error is a `502 Bad Gateway`, except under Nx's
// `/v1/cache/`, where Nx would fail the task: there a read is a miss and a write succeeds.
func TestCacheStoreError(t *testing.T) {
	server := httptest.NewServer(&Cache{
		Logger: zap.NewNop(),
		Store:  failingStore{},
	})
	defer server.Close()

	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
	}{
		{name: "get", method: http.MethodGet, path: "/gradle/abc", wantStatus: http.StatusBadGateway},
		{name: "put", method: http.MethodPut, path: "/gradle/abc", wantStatus: http.StatusBadGateway},
		{name: "nx get", method: http.MethodGet, path: "/nx/v1/cache/123", wantStatus: http.StatusNotFound},
		{name: "nx head", method: http.MethodHead, path: "/nx/v1/cache/123", wantStatus: http.StatusNotFound},
		{name: "nx put", method: http.MethodPut, path: "/nx/v1/cache/123", wantStatus: http.StatusOK},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request, err := http.NewRequest(test.method, server.URL+test.path, strings.NewReader("hello"))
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
		})
	}
}

type failingStore struct{}

func (failingStore) Delete(context.Context, string) error {
	return errors.New("store is down")
}

func (failingStore) Get(context.Context, string) (io.ReadCloser, int64, error) {
	return nil, 0, errors.New("store is down")
}

func (failingStore) Put(_ context.Context, _ string, body io.Reader, _ int64) error {
	_, _ = io.Copy(io.Discard, body)
	return errors.New("store is down")
}

func (failingStore) Stat(context.Context, string) (int64, error) {
	return 0, errors.New("store is down")
}
