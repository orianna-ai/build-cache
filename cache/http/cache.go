package http

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"time"

	"github.com/orianna-ai/build-cache/store"
)

// Cache is an HTTP cache: `GET` and `HEAD` read an entry, `PUT` writes one, and `DELETE` removes
// one, with the request path as its key. That's the protocol of ccache's `http` remote storage,
// Gradle's HTTP build cache, Bazel's HTTP remote cache, Nx's self-hosted remote cache and
// Turborepo's remote cache, so one cache serves all of them. A miss is a `404 Not Found`, which every client treats as a miss. A
// store error is a `502 Bad Gateway`, which clients report and then build without the cache,
// except Nx, which fails the task.
type Cache struct {
	// Logger logs requests that fail for any reason other than a miss.
	Logger *slog.Logger

	// Store is where the cache keeps its entries, each under `http/` and the request path.
	Store store.Store
}

// Serve answers HTTP requests on `listener` until `ctx` is done, then waits up to 10 seconds for
// the requests in flight to finish.
func (c *Cache) Serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{Handler: c}

	go func() {
		<-ctx.Done()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := server.Shutdown(shutdownCtx); err != nil {
			c.Logger.Warn("failed to shut down http cache", slog.Any("error", err))
		}
	}()

	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}

// ServeHTTP answers a single request: `GET` and `HEAD` read the entry at the request path, `PUT`
// writes it, and `DELETE` removes it. A `GET` of `/turbo/v8/artifacts/status`, Turborepo's status
// check under the path `setup turbo` points it at, reports remote caching as enabled, which
// Turborepo otherwise warns is unavailable.
func (c *Cache) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method == http.MethodGet && request.URL.Path == "/turbo/v8/artifacts/status" {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"status":"enabled"}`)
		return
	}

	key := path.Join("http", path.Clean("/"+request.URL.Path))

	var err error

	switch request.Method {
	case http.MethodDelete:
		err = c.Store.Delete(request.Context(), key)

	case http.MethodGet:
		err = c.get(writer, request, key)

	case http.MethodHead:
		var size int64
		if size, err = c.Store.Stat(request.Context(), key); err == nil {
			writer.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		}

	case http.MethodPut:
		err = c.put(request, key)

	default:
		writer.Header().Set("Allow", "DELETE, GET, HEAD, PUT")
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if errors.Is(err, store.ErrNotFound) {
		http.Error(writer, "not found", http.StatusNotFound)
	} else if err != nil {
		c.Logger.Warn(
			"failed to serve request",
			slog.String("method", request.Method),
			slog.String("key", key),
			slog.Any("error", err),
		)

		http.Error(writer, err.Error(), http.StatusBadGateway)
	}
}

// casPath matches the path of an entry in Bazel's content-addressed store, whose name is the
// SHA-256 hash of its contents.
var casPath = regexp.MustCompile(`/cas/([0-9a-f]{64})$`)

// get streams the entry at `key` to the response. Once the first byte has been written the status
// can't change, so an error after that is only logged and the client sees a short body. An entry in
// Bazel's content-addressed store that doesn't match its hash is deleted once it's been sent, so
// the next upload of it is stored rather than kept out by the corrupt one.
func (c *Cache) get(writer http.ResponseWriter, request *http.Request, key string) error {
	body, size, err := c.Store.Get(request.Context(), key)
	if err != nil {
		return err
	}
	defer body.Close()

	writer.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	writer.Header().Set("Content-Type", "application/octet-stream")

	hasher := sha256.New()
	match := casPath.FindStringSubmatch(key)

	destination := io.Writer(writer)
	if match != nil {
		destination = io.MultiWriter(writer, hasher)
	}

	if _, err := io.Copy(destination, body); err != nil {
		c.Logger.Warn("failed to send entry", slog.String("key", key), slog.Any("error", err))
		return nil
	}

	// The client may hang up as soon as it has the entry, so the delete outlives the request.
	if match != nil && hex.EncodeToString(hasher.Sum(nil)) != match[1] {
		deleteErr := c.Store.Delete(context.WithoutCancel(request.Context()), key)
		err := errors.Join(fmt.Errorf("%s is corrupt", key), deleteErr)
		c.Logger.Warn("found a corrupt entry", slog.String("key", key), slog.Any("error", err))
	}

	return nil
}

// put stores the request body at `key`, streaming it to the store as it arrives, even when it's
// sent without a `Content-Length`.
func (c *Cache) put(request *http.Request, key string) error {
	return c.Store.Put(request.Context(), key, request.Body, request.ContentLength)
}
