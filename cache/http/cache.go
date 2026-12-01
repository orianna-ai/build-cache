package http

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/orianna-ai/build-cache/metrics"
	"github.com/orianna-ai/build-cache/store"
)

// Cache is an HTTP cache: `GET` and `HEAD` read an entry, `PUT` writes one, and `DELETE` removes
// one, with the request path as its key. That's the protocol of ccache's `http` remote storage,
// Gradle's HTTP build cache and Bazel's HTTP remote cache, so one cache serves all of them. A miss
// is a `404 Not Found`, which every client treats as a miss. A store error is a `502 Bad Gateway`,
// which clients report and then build without the cache.
type Cache struct {
	// Logger logs requests that fail for any reason other than a miss.
	Logger *zap.Logger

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
			c.Logger.Warn("failed to shut down http cache", zap.Error(err))
		}
	}()

	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}

// ServeHTTP answers a single request: `GET` and `HEAD` read the entry at the request path, `PUT`
// writes it, and `DELETE` removes it.
func (c *Cache) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	key := path.Join("http", path.Clean("/"+request.URL.Path))

	measurement := metrics.StartRequest(request.Context(), "http", strings.ToLower(request.Method))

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
		measurement.End(request.Context(), metrics.Error)
		return
	}

	switch {
	case errors.Is(err, store.ErrNotFound):
		measurement.End(request.Context(), metrics.Miss)
	case err != nil:
		measurement.End(request.Context(), metrics.Error)
	case request.Method == http.MethodGet || request.Method == http.MethodHead:
		measurement.End(request.Context(), metrics.Hit)
	default:
		measurement.End(request.Context(), metrics.OK)
	}

	if errors.Is(err, store.ErrNotFound) {
		http.Error(writer, "not found", http.StatusNotFound)
	} else if err != nil {
		c.Logger.Warn(
			"failed to serve request",
			zap.String("method", request.Method),
			zap.String("key", key),
			zap.Error(err),
		)

		http.Error(writer, err.Error(), http.StatusBadGateway)
	}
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
		c.Logger.Warn("failed to send entry", zap.String("key", key), zap.Error(err))
	}

	return nil
}

// put stores the request body at `key`. A store needs to know an entry's size up front, so a body
// sent without a `Content-Length` is spooled to a temporary file first to find it.
func (c *Cache) put(request *http.Request, key string) error {
	body := request.Body
	size := request.ContentLength

	if size < 0 {
		file, err := os.CreateTemp("", "build-cache-*")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		defer file.Close()

		if size, err = io.Copy(file, request.Body); err != nil {
			return err
		}

		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}

		body = file
	}

	return c.Store.Put(request.Context(), key, body, size)
}
