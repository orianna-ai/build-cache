// Package httpcache serves a cache over plain HTTP: `GET` and `HEAD` read an entry, `PUT` writes
// one, and `DELETE` removes one, with the request path as its key. That's the protocol of ccache's
// `http` remote storage, Gradle's HTTP build cache and Bazel's HTTP remote cache, so one handler
// serves all of them.
package httpcache

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"

	"go.uber.org/zap"

	"github.com/orianna-ai/build-cache/storage"
)

// Handler is an HTTP cache. A miss is a `404 Not Found`, which every client treats as a miss. A
// storage error is a `502 Bad Gateway`, which clients report and then build without the cache.
type Handler struct {
	Logger  *zap.Logger
	Storage storage.Storage
}

func (h *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	key := path.Join("http", path.Clean("/"+request.URL.Path))

	var err error

	switch request.Method {
	case http.MethodDelete:
		err = h.Storage.Delete(request.Context(), key)

	case http.MethodGet:
		err = h.get(writer, request, key)

	case http.MethodHead:
		var size int64
		if size, err = h.Storage.Stat(request.Context(), key); err == nil {
			writer.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		}

	case http.MethodPut:
		err = h.put(request, key)

	default:
		writer.Header().Set("Allow", "DELETE, GET, HEAD, PUT")
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if errors.Is(err, storage.ErrNotFound) {
		http.Error(writer, "not found", http.StatusNotFound)
	} else if err != nil {
		h.Logger.Warn(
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
func (h *Handler) get(writer http.ResponseWriter, request *http.Request, key string) error {
	body, size, err := h.Storage.Get(request.Context(), key)
	if err != nil {
		return err
	}
	defer body.Close()

	writer.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	writer.Header().Set("Content-Type", "application/octet-stream")

	if _, err := io.Copy(writer, body); err != nil {
		h.Logger.Warn("failed to send entry", zap.String("key", key), zap.Error(err))
	}

	return nil
}

// put stores the request body at `key`. Storage needs to know an entry's size up front, so a body
// sent without a `Content-Length` is spooled to a temporary file first to find it.
func (h *Handler) put(request *http.Request, key string) error {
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

	return h.Storage.Put(request.Context(), key, body, size)
}
