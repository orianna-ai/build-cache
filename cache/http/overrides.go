package http

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/orianna-ai/build-cache/store"
)

// handler answers a request, or returns the error that kept it from answering.
type handler func(writer http.ResponseWriter, request *http.Request) error

// override answers the requests one tool needs answered differently, and hands every other
// request to `next`.
type override func(cache *Cache, next handler) handler

// overrides holds one override per tool: everything the cache does for it and not for the others.
var overrides = []override{
	nxOverride,
	sccacheOverride,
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

// sccacheOverride answers the WebDAV requests sccache makes for an entry's directories before
// it writes the entry, under the path `setup sccache` points it at. Entries have no directories, so
// a `MKCOL` creates nothing, and a `PROPFIND` describes a path that ends in a slash as a directory
// that exists and any other path as the entry there. sccache only stops making these requests with
// a setting its older releases refuse to start with.
func sccacheOverride(cache *Cache, next handler) handler {
	return func(writer http.ResponseWriter, request *http.Request) error {
		if !strings.HasPrefix(path.Clean("/"+request.URL.Path)+"/", "/sccache/") {
			return next(writer, request)
		}

		switch request.Method {
		case "MKCOL":
			writer.WriteHeader(http.StatusCreated)

			return nil

		case "PROPFIND":
			err := cache.propfind(writer, request)
			if err == nil {
				return nil
			}

			if !errors.Is(err, store.ErrNotFound) {
				cache.warn(request, err)
			}

			http.Error(writer, "not found", http.StatusNotFound)

			return nil

		default:
			return next(writer, request)
		}
	}
}

// propfind describes the request path in a `207 Multi-Status`. The store keeps no modification
// times, and sccache rejects a description without one, so it's always the current time.
func (c *Cache) propfind(writer http.ResponseWriter, request *http.Request) error {
	_, _ = io.Copy(io.Discard, request.Body)

	properties := "<D:resourcetype><D:collection/></D:resourcetype>"

	if !strings.HasSuffix(request.URL.Path, "/") {
		size, err := c.Store.Stat(request.Context(), path.Join("http", path.Clean("/"+request.URL.Path)))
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
