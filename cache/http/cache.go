package http

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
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
// Turborepo's remote cache, so one cache serves all of them. `MKCOL` and `PROPFIND` are answered
// as far as sccache's WebDAV storage needs, which checks for an entry's directories and creates
// them before it writes the entry. A miss is a `404 Not Found`, which every client treats as a miss. A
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
// writes it, and `DELETE` removes it. A `GET` of `/turbo/v8/artifacts/status`, Turborepo's status
// check under the path `setup turbo` points it at, reports remote caching as enabled, which
// Turborepo otherwise warns is unavailable. Entries have no directories, so a `MKCOL` creates
// nothing and a `PROPFIND` reports every path that ends in a slash as a directory that exists, and
// any other path as the entry there. A read the store fails is answered as a miss. A write it
// fails is answered as stored for Nx, which fails a task on an error, and as an error for every other
// tool, since Bazel would otherwise upload a record that points at outputs the store doesn't have.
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

	case "MKCOL":
		writer.WriteHeader(http.StatusCreated)

	case "PROPFIND":
		err = c.propfind(writer, request, key)

	default:
		writer.Header().Set("Allow", "DELETE, GET, HEAD, MKCOL, PROPFIND, PUT")
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err == nil {
		return
	}

	if !errors.Is(err, store.ErrNotFound) {
		c.Logger.Warn(
			"failed to serve request",
			slog.String("method", request.Method),
			slog.String("key", key),
			slog.Any("error", err),
		)
	}

	switch request.Method {
	case http.MethodGet, http.MethodHead, "PROPFIND":
		http.Error(writer, "not found", http.StatusNotFound)
	case http.MethodPut:
		if !strings.HasPrefix(key, "http/nx/") {
			http.Error(writer, err.Error(), http.StatusBadGateway)
		}
	default:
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
		c.Logger.Warn("failed to send entry", slog.String("key", key), slog.Any("error", err))
	}

	return nil
}

// propfind describes the request path as WebDAV does, in a `207 Multi-Status`: as a directory if it
// ends in a slash, and otherwise as the entry at `key`, with its size. The store keeps no
// modification times, and sccache's WebDAV client rejects a description without one, so it's
// always the current time.
func (c *Cache) propfind(writer http.ResponseWriter, request *http.Request, key string) error {
	_, _ = io.Copy(io.Discard, request.Body)

	properties := "<D:resourcetype><D:collection/></D:resourcetype>"

	if !strings.HasSuffix(request.URL.Path, "/") {
		size, err := c.Store.Stat(request.Context(), key)
		if err != nil {
			return err
		}

		properties = fmt.Sprintf("<D:resourcetype/><D:getcontentlength>%d</D:getcontentlength>", size)
	}

	var href strings.Builder
	if err := xml.EscapeText(&href, []byte(request.URL.EscapedPath())); err != nil {
		return err
	}

	writer.Header().Set("Content-Type", "application/xml; charset=utf-8")
	writer.WriteHeader(http.StatusMultiStatus)

	_, _ = fmt.Fprintf(
		writer,
		`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:"><D:response><D:href>%s</D:href><D:propstat><D:prop>%s<D:getlastmodified>%s</D:getlastmodified></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`,
		href.String(),
		properties,
		time.Now().UTC().Format(http.TimeFormat),
	)

	return nil
}

// put stores the request body at `key`, streaming it to the store as it arrives, even when it's
// sent without a `Content-Length`. It reads the rest of the body if the store doesn't, as when the
// entry already exists, so the client can finish sending it rather than lose the connection.
func (c *Cache) put(request *http.Request, key string) error {
	err := c.Store.Put(request.Context(), key, request.Body, request.ContentLength)
	_, _ = io.Copy(io.Discard, request.Body)

	return err
}
