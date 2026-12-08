package http

import (
	"io"
	"net/http"
	"path"
	"strings"
)

// handler answers a request, or returns the error that kept it from answering.
type handler func(writer http.ResponseWriter, request *http.Request) error

// override answers the requests one tool needs answered differently, and hands every other
// request to `next`.
type override func(cache *Cache, next handler) handler

// overrides holds one override per tool: everything the cache does for it and not for the others.
var overrides = []override{
	nxOverride,
	turboOverride,
}

// nxOverride answers a write the store fails as stored. Nx fails a task on an error, where every
// other tool builds on without the cache.
func nxOverride(cache *Cache, next handler) handler {
	return func(writer http.ResponseWriter, request *http.Request) error {
		if request.Method != http.MethodPut || !strings.HasPrefix(path.Clean("/"+request.URL.Path), "/nx/") {
			return next(writer, request)
		}

		if err := next(writer, request); err != nil {
			cache.warn(request, err)
		}

		return nil
	}
}

// turboOverride reports remote caching as enabled to Turborepo's status check, under the path
// `setup turbo` points it at. Turborepo otherwise warns that remote caching is unavailable.
func turboOverride(_ *Cache, next handler) handler {
	return func(writer http.ResponseWriter, request *http.Request) error {
		if request.Method != http.MethodGet || request.URL.Path != "/turbo/v8/artifacts/status" {
			return next(writer, request)
		}

		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"status":"enabled"}`)

		return nil
	}
}
