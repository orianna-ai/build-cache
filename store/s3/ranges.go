package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"

	"github.com/orianna-ai/build-cache/store"
)

// readPartSize is how much of an object the read endpoint is first asked for. An object of up to
// this size is read in one request.
var readPartSize int64 = 16 << 20

// maxCachedSize is the largest object Cloudflare caches. The rest of a larger object is read from
// the S3 API in byte ranges, several at a time, since the read endpoint would serve it from R2 in
// one stream anyway.
var maxCachedSize int64 = 512 << 20

// errObjectChanged is why an object can't be read once it has been replaced since its read started.
var errObjectChanged = errors.New("the object changed while it was read")

// readRanges opens the object at `key`. It asks the read endpoint for the object's first
// `readPartSize` bytes, whose response gives the object's size, so a small object takes one request
// and a large one needn't be stat'ed first. The rest of a large object is read only if the object is
// still the one the first response was for.
func (s *Store) readRanges(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	response, err := s.request(ctx, http.MethodGet, key, http.Header{
		"Range": {fmt.Sprintf("bytes=0-%d", readPartSize-1)},
	})
	if err != nil {
		return nil, 0, err
	}

	first := drainingBody{response.Body}

	switch response.StatusCode {
	case http.StatusOK:
		if response.ContentLength < 0 {
			first.Close()
			return nil, 0, fmt.Errorf("GET %s: no Content-Length", response.Request.URL)
		}

		return first, response.ContentLength, nil

	case http.StatusPartialContent:
		var start, end, size int64
		if _, err := fmt.Sscanf(response.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &size); err != nil || start != 0 || end+1 != response.ContentLength {
			first.Close()
			return nil, 0, fmt.Errorf("GET %s: unexpected Content-Range %q", response.Request.URL, response.Header.Get("Content-Range"))
		}

		if end+1 == size {
			return first, size, nil
		}

		etag := response.Header.Get("ETag")
		if etag == "" || strings.HasPrefix(etag, "W/") {
			first.Close()
			return nil, 0, fmt.Errorf("GET %s: no strong ETag to read the rest of the object by", response.Request.URL)
		}

		rest, err := s.readRest(ctx, key, etag, end+1, size)
		if err != nil {
			first.Close()
			return nil, 0, err
		}

		return readCloser{io.MultiReader(first, rest), first, rest}, size, nil

	case http.StatusRequestedRangeNotSatisfiable:
		first.Close()

		if response.Header.Get("Content-Range") == "bytes */0" {
			return io.NopCloser(bytes.NewReader(nil)), 0, nil
		}

		return nil, 0, fmt.Errorf("GET %s: %s", response.Request.URL, response.Status)

	case http.StatusNotFound:
		first.Close()
		return nil, 0, store.ErrNotFound

	default:
		first.Close()
		return nil, 0, fmt.Errorf("GET %s: %s", response.Request.URL, response.Status)
	}
}

// readRest reads the object at `key` from byte `start` on, if it's still the object whose ETag is
// `etag`. An object Cloudflare can cache is read from the read endpoint, and a larger one from the
// S3 API in byte ranges, several at a time.
func (s *Store) readRest(ctx context.Context, key string, etag string, start int64, size int64) (io.ReadCloser, error) {
	if size <= maxCachedSize {
		response, err := s.request(ctx, http.MethodGet, key, http.Header{
			"Range": {fmt.Sprintf("bytes=%d-%d", start, size-1)},
		})
		if err != nil {
			return nil, err
		}

		body := drainingBody{response.Body}

		// Cloudflare ignores If-Match, so the response's ETag is checked instead.
		if response.StatusCode != http.StatusPartialContent {
			body.Close()
			return nil, fmt.Errorf("GET %s bytes %d-: %s", response.Request.URL, start, response.Status)
		} else if response.Header.Get("ETag") != etag {
			body.Close()
			return nil, fmt.Errorf("GET %s bytes %d-: %w", response.Request.URL, start, errObjectChanged)
		}

		return body, nil
	}

	output, err := s.transfers.GetObject(ctx, &transfermanager.GetObjectInput{
		Bucket:  aws.String(s.config.Bucket),
		IfMatch: aws.String(etag),
		Key:     aws.String(s.key(key)),
		Range:   aws.String(fmt.Sprintf("bytes=%d-%d", start, size-1)),
	})
	if err != nil {
		return nil, err
	}

	// The transfer manager reads the object's ETag before it reads any of its byte ranges, which
	// then each require that ETag.
	if aws.ToString(output.ETag) != etag {
		return nil, errObjectChanged
	}

	return io.NopCloser(output.Body), nil
}

// readCloser reads an object from the response for its first bytes, then from its rest, and closes
// both.
type readCloser struct {
	io.Reader
	first io.Closer
	rest  io.Closer
}

func (r readCloser) Close() error {
	return errors.Join(r.first.Close(), r.rest.Close())
}
