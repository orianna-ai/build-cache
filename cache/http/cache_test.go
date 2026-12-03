package http

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
		{name: "put existing", method: http.MethodPut, path: "/cache/ab/cdef", body: strings.NewReader("goodbye"), wantStatus: http.StatusOK},
		{name: "kept", method: http.MethodGet, path: "/cache/ab/cdef", wantStatus: http.StatusOK, wantBody: "hello"},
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

// TestCacheDeletesCorruptCASEntries checks that an entry in Bazel's content-addressed store that
// doesn't match its hash is still sent, and is then deleted, while one that matches is kept.
func TestCacheDeletesCorruptCASEntries(t *testing.T) {
	hello := sha256.Sum256([]byte("hello"))
	good := "/bazel/cas/" + hex.EncodeToString(hello[:])
	bad := "/bazel/cas/" + strings.Repeat("0", 64)

	s := memory.NewStore(memory.Config{
		Entries: map[string][]byte{"http" + good: []byte("hello"), "http" + bad: []byte("hello")},
	})

	server := httptest.NewServer(&Cache{Logger: slog.New(slog.DiscardHandler), Store: s})
	defer server.Close()

	for _, path := range []string{good, bad} {
		response, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}

		body, err := io.ReadAll(response.Body)
		response.Body.Close()

		if err != nil || string(body) != "hello" {
			t.Fatalf("got %q (%v) from %s, want %q", body, err, path, "hello")
		}
	}

	if _, err := s.Stat(context.Background(), "http"+good); err != nil {
		t.Fatalf("got %v for the matching entry, want it kept", err)
	}

	// The client has the whole entry before the server deletes it, so this waits for the delete.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		_, err := s.Stat(context.Background(), "http"+bad)
		if errors.Is(err, store.ErrNotFound) {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("got %v for the corrupt entry, want it deleted", err)
		}
	}
}
