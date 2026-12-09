package http

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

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
	server := &http.Server{Handler: otelhttp.NewHandler(c, "build-cache")}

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
// writes it, and `DELETE` removes it, apart from what a tool needs answered differently, which is
// in `overrides`. A read the store fails is answered as a miss, and a write it fails as an error,
// since Bazel would otherwise upload a record that points at outputs the store doesn't have.
func (c *Cache) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	serve := c.serve
	for _, override := range overrides {
		serve = override(c, serve)
	}

	err := serve(writer, request)
	if err == nil {
		return
	}

	if !errors.Is(err, store.ErrNotFound) {
		c.warn(request, err)
	}

	switch request.Method {
	case http.MethodGet, http.MethodHead:
		http.Error(writer, "not found", http.StatusNotFound)
	default:
		http.Error(writer, err.Error(), http.StatusBadGateway)
	}
}

// serve reads, writes or removes the entry at the request path, and returns the store's error if
// it fails before anything is written to the response.
func (c *Cache) serve(writer http.ResponseWriter, request *http.Request) error {
	key := path.Join("http", path.Clean("/"+request.URL.Path))

	switch request.Method {
	case http.MethodDelete:
		return c.Store.Delete(request.Context(), key)

	case http.MethodGet:
		return c.get(writer, request, key)

	case http.MethodHead:
		size, err := c.Store.Stat(request.Context(), key)
		if err != nil {
			return err
		}

		writer.Header().Set("Content-Length", strconv.FormatInt(size, 10))

		return nil

	case http.MethodPut:
		return c.put(request, key)

	default:
		writer.Header().Set("Allow", "DELETE, GET, HEAD, PUT")
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)

		return nil
	}
}

func (c *Cache) warn(request *http.Request, err error) {
	c.Logger.Warn(
		"failed to serve request",
		slog.String("method", request.Method),
		slog.String("key", path.Join("http", path.Clean("/"+request.URL.Path))),
		slog.Any("error", err),
	)
}

// get streams the entry at `key` to the response. Once the first byte has been written the status
// can't change, so an error after that is only logged and the client sees a short body.
func (c *Cache) get(writer http.ResponseWriter, request *http.Request, key string) error {
	body, size, err := c.Store.Get(request.Context(), key)
	if err != nil {
		return err
	}
	defer body.Close()

	writer.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	writer.Header().Set("Content-Type", "application/octet-stream")

	if _, err := io.Copy(writer, body); err != nil {
		c.Logger.Warn("failed to send entry", slog.String("key", key), slog.Any("error", err))
	}

	return nil
}

// put stores the request body at `key`, streaming it to the store as it arrives, even when it's
// sent without a `Content-Length`. It reads the rest of the body if the store doesn't, as when the
// entry already exists, so the client can finish sending it rather than lose the connection.
//
// Entries `build-cache run` saves, under `run/`, are stored as `Cache-Control: no-store`. Their
// keys are names, not hashes of their contents, and `run --reset` or a corrupt entry replaces
// what's under one, so a read endpoint's edge cache would otherwise keep serving the old entry.
func (c *Cache) put(request *http.Request, key string) error {
	var options []store.PutOption
	if strings.HasPrefix(key, "http/run/") {
		options = append(options, store.WithCacheControl("no-store"))
	}

	err := c.Store.Put(request.Context(), key, request.Body, request.ContentLength, options...)
	_, _ = io.Copy(io.Discard, request.Body)

	return err
}
