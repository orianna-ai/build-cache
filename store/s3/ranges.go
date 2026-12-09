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
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/orianna-ai/build-cache/store"
)

// readPartSize is the size of each byte range a large object is read from the read endpoint in. An
// object of up to this size is read in one request.
var readPartSize int64 = 16 << 20

// errObjectChanged is why a range can't be read once the object has been replaced since its read
// started.
var errObjectChanged = errors.New("the object changed while it was read")

// readConcurrency bounds the byte ranges of one object read, or held in memory, at a time.
const readConcurrency = 8

// readRanges opens the object at `key` from the read endpoint. It requests the object's first
// `readPartSize` bytes, whose response gives the object's size, so a small object takes one request
// and a large one needn't be stat'ed first. The rest of a large object is requested in byte ranges,
// several at a time, as it's read, each only if the object is still the one the first response was
// for.
func (s *Store) readRanges(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	partSize := readPartSize

	response, err := s.request(ctx, http.MethodGet, key, http.Header{
		"Range": {fmt.Sprintf("bytes=0-%d", partSize-1)},
	})
	if err != nil {
		return nil, 0, err
	}

	body := drainingBody{response.Body}

	switch response.StatusCode {
	case http.StatusOK:
		if response.ContentLength < 0 {
			body.Close()
			return nil, 0, fmt.Errorf("GET %s: no Content-Length", response.Request.URL)
		}

		return body, response.ContentLength, nil

	case http.StatusPartialContent:
		var start, end, size int64
		if _, err := fmt.Sscanf(response.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &size); err != nil || start != 0 || end+1 != response.ContentLength {
			body.Close()
			return nil, 0, fmt.Errorf("GET %s: unexpected Content-Range %q", response.Request.URL, response.Header.Get("Content-Range"))
		}

		if end+1 == size {
			return body, size, nil
		}

		etag := response.Header.Get("ETag")
		if etag == "" || strings.HasPrefix(etag, "W/") {
			body.Close()
			return nil, 0, fmt.Errorf("GET %s: no strong ETag to read the rest of the object by", response.Request.URL)
		}

		return s.newRangeReader(ctx, key, etag, body, end+1, size, partSize), size, nil

	case http.StatusRequestedRangeNotSatisfiable:
		body.Close()

		if response.Header.Get("Content-Range") == "bytes */0" {
			return io.NopCloser(bytes.NewReader(nil)), 0, nil
		}

		return nil, 0, fmt.Errorf("GET %s: %s", response.Request.URL, response.Status)

	case http.StatusNotFound:
		body.Close()
		return nil, 0, store.ErrNotFound

	default:
		body.Close()
		return nil, 0, fmt.Errorf("GET %s: %s", response.Request.URL, response.Status)
	}
}

// readRange reads bytes `start` through `end` of the object at `key`, if it's still the object
// whose ETag is `etag`. It reads them from the read endpoint, or from the S3 API if that fails.
func (s *Store) readRange(ctx context.Context, key string, etag string, start int64, end int64) ([]byte, error) {
	data, err := s.readRangeFromReadEndpoint(ctx, key, etag, start, end)
	if err == nil || ctx.Err() != nil || errors.Is(err, errObjectChanged) {
		return data, err
	}

	output, err := s.s3Client.GetObject(ctx, &awss3.GetObjectInput{
		Bucket:  aws.String(s.config.Bucket),
		IfMatch: aws.String(etag),
		Key:     aws.String(s.key(key)),
		Range:   aws.String(fmt.Sprintf("bytes=%d-%d", start, end)),
	})
	if err != nil {
		return nil, err
	}
	defer output.Body.Close()

	if aws.ToString(output.ETag) != etag {
		return nil, fmt.Errorf("bytes %d-%d: %w", start, end, errObjectChanged)
	}

	return readPart(output.Body, start, end)
}

func (s *Store) readRangeFromReadEndpoint(ctx context.Context, key string, etag string, start int64, end int64) ([]byte, error) {
	response, err := s.request(ctx, http.MethodGet, key, http.Header{
		"If-Match": {etag},
		"Range":    {fmt.Sprintf("bytes=%d-%d", start, end)},
	})
	if err != nil {
		return nil, err
	}

	body := drainingBody{response.Body}
	defer body.Close()

	// Cloudflare ignores If-Match, so a changed object shows in the response's ETag rather than a
	// 412 from the read endpoint.
	if response.StatusCode == http.StatusPreconditionFailed || (response.StatusCode == http.StatusPartialContent && response.Header.Get("ETag") != etag) {
		return nil, fmt.Errorf("GET %s bytes %d-%d: %w", response.Request.URL, start, end, errObjectChanged)
	} else if response.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("GET %s bytes %d-%d: %s", response.Request.URL, start, end, response.Status)
	}

	return readPart(body, start, end)
}

// readPart reads bytes `start` through `end` of an object from `body`, and fails if it holds fewer
// or more.
func readPart(body io.Reader, start int64, end int64) ([]byte, error) {
	data := make([]byte, end-start+1)
	if _, err := io.ReadFull(body, data); err != nil {
		return nil, fmt.Errorf("bytes %d-%d: %w", start, end, err)
	}

	if n, _ := body.Read(make([]byte, 1)); n != 0 {
		return nil, fmt.Errorf("bytes %d-%d: more than %d bytes", start, end, len(data))
	}

	return data, nil
}

// rangeReader reads an object from the response for its first bytes, then from its remaining byte
// ranges, which are fetched up to `readConcurrency` ahead of what's been read.
type rangeReader struct {
	cancel  context.CancelFunc
	current io.Reader
	first   io.Closer
	parts   chan chan part
}

// part is a byte range of an object, or why it couldn't be read.
type part struct {
	data []byte
	err  error
}

func (s *Store) newRangeReader(ctx context.Context, key string, etag string, first io.ReadCloser, offset int64, size int64, partSize int64) *rangeReader {
	ctx, cancel := context.WithCancel(ctx)

	parts := make(chan chan part, readConcurrency-1)

	go func() {
		defer close(parts)

		for start := offset; start < size; start += partSize {
			end := min(start+partSize, size) - 1

			result := make(chan part, 1)

			select {
			case parts <- result:
			case <-ctx.Done():
				return
			}

			go func() {
				data, err := s.readRange(ctx, key, etag, start, end)
				result <- part{data: data, err: err}
			}()
		}
	}()

	return &rangeReader{cancel: cancel, current: first, first: first, parts: parts}
}

func (r *rangeReader) Read(p []byte) (int, error) {
	for {
		if r.current != nil {
			n, err := r.current.Read(p)
			if errors.Is(err, io.EOF) {
				r.current = nil
				err = nil
			}

			if n > 0 || err != nil {
				return n, err
			}

			continue
		}

		result, ok := <-r.parts
		if !ok {
			return 0, io.EOF
		}

		part := <-result
		if part.err != nil {
			return 0, part.err
		}

		r.current = bytes.NewReader(part.data)
	}
}

// Close stops reading the object's ranges and closes the response for its first bytes.
func (r *rangeReader) Close() error {
	r.cancel()

	return r.first.Close()
}
