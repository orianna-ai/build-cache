package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	transfermanagertypes "github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager/types"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/orianna-ai/build-cache/store"
)

// readPartSize is how much of an object the read endpoint is first asked for. An object of up to
// this size is read in one request.
var readPartSize int64 = 16 << 20

// maxCachedSize is the largest object whose rest is read from the read endpoint. The rest of a
// larger object is read from the S3 API in byte ranges, several at a time.
var maxCachedSize int64 = 512 << 20

// errObjectChanged is why an object can't be read once it has been replaced since its read started.
var errObjectChanged = errors.New("the object changed while it was read")

// Store is a `store.Store` backed by an S3 bucket, or a bucket in a service that speaks S3's API.
type Store struct {
	config     Config
	readClient *http.Client
	s3Client   *awss3.Client
	transfers  *transfermanager.Client
	mutex      sync.Mutex
	uploads    map[string]*upload
}

// upload is a Put in progress, which other Puts of its key wait on rather than upload again.
type upload struct {
	done chan struct{}
	err  error
}

// NewStore constructs a store for the bucket in `config`.
func NewStore(ctx context.Context, config Config) (*Store, error) {
	httpClient := awshttp.NewBuildableClient().WithTransportOptions(func(transport *http.Transport) {
		configureTransport(transport, config)
	})

	options := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithHTTPClient(httpClient),
		awsconfig.WithRequestChecksumCalculation(aws.RequestChecksumCalculationWhenRequired),
		awsconfig.WithResponseChecksumValidation(aws.ResponseChecksumValidationWhenRequired),
	}

	if config.Region != "" {
		options = append(options, awsconfig.WithRegion(config.Region))
	}

	awsConfig, err := awsconfig.LoadDefaultConfig(ctx, options...)
	if err != nil {
		return nil, err
	}

	if httpClient, ok := awsConfig.HTTPClient.(*awshttp.BuildableClient); ok {
		awsConfig.HTTPClient = &http.Client{Transport: otelhttp.NewTransport(httpClient.GetTransport())}
	}

	s3Client := awss3.NewFromConfig(awsConfig, func(options *awss3.Options) {
		options.APIOptions = append(options.APIOptions, v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware)

		if config.Endpoint != "" {
			options.BaseEndpoint = aws.String(config.Endpoint)
			options.UsePathStyle = true
		}
	})

	config.ReadEndpoint = strings.TrimSuffix(config.ReadEndpoint, "/")

	store := &Store{
		config:   config,
		s3Client: s3Client,
		uploads:  map[string]*upload{},
		transfers: transfermanager.New(s3Client, func(options *transfermanager.Options) {
			options.GetObjectType = transfermanagertypes.GetObjectRanges
			options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		}),
	}

	if config.ReadEndpoint != "" {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.DisableCompression = true
		configureTransport(transport, config)

		store.readClient = &http.Client{Transport: otelhttp.NewTransport(transport)}
	}

	return store, nil
}

// configureTransport caps a transport's connections and times out requests on dead ones.
func configureTransport(transport *http.Transport, config Config) {
	transport.ForceAttemptHTTP2 = true
	transport.HTTP2 = &http.HTTP2Config{SendPingTimeout: 30 * time.Second}
	transport.MaxConnsPerHost = config.MaxConnections
	transport.MaxIdleConnsPerHost = config.MaxConnections
	transport.ResponseHeaderTimeout = time.Minute
}

// Get opens the object at `key`, or returns `store.ErrNotFound` if there's none. It reads from the
// read endpoint, and if there's no read endpoint or it fails, from the S3 API. Either way, a large
// object is downloaded in byte ranges, several at a time, as it's read.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	if s.config.ReadEndpoint != "" {
		body, size, err := s.readRanges(ctx, key)
		if err == nil || errors.Is(err, store.ErrNotFound) {
			return body, size, err
		}
	}

	output, err := s.transfers.GetObject(ctx, &transfermanager.GetObjectInput{
		Bucket: aws.String(s.config.Bucket),
		Key:    aws.String(s.key(key)),
	})

	var noSuchKey *types.NoSuchKey
	var notFound *types.NotFound
	if errors.As(err, &noSuchKey) || errors.As(err, &notFound) {
		return nil, 0, store.ErrNotFound
	} else if err != nil {
		return nil, 0, err
	}

	return io.NopCloser(output.Body), aws.ToInt64(output.ContentLength), nil
}

// readRanges opens the object at `key` from the read endpoint. It asks for the object's first
// `readPartSize` bytes, whose response gives its size, then reads the rest with `readRest`.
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

		// The first part is read before the rest is requested, so that its connection is free for
		// the rest's request.
		part, err := io.ReadAll(first)
		first.Close()
		if err != nil {
			return nil, 0, fmt.Errorf("GET %s: %w", response.Request.URL, err)
		}

		rest, err := s.readRest(ctx, key, etag, end+1, size)
		if err != nil {
			return nil, 0, err
		}

		return struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(part), rest), rest}, size, nil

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
// `etag`. An object of up to `maxCachedSize` is read from the read endpoint, and a larger one from
// the S3 API in byte ranges, several at a time.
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

// Put uploads `body` unless the bucket already has an object at `key`. R2 throttles concurrent
// writes to one object, so concurrent Puts of one key share one upload, and a 429 counts as success
// if the object exists afterwards.
//
// A body of up to 16 MiB is sent in one `PutObject`, and a larger one in parts, several at a time,
// as it's read, so its size needn't be known and it can be larger than the 5 GiB a `PutObject` can
// take. Every request is sent from a buffer, so the SDK can retry one that fails.
func (s *Store) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	s.mutex.Lock()
	for s.uploads[key] != nil {
		other := s.uploads[key]
		s.mutex.Unlock()

		select {
		case <-other.done:
			if other.err == nil {
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}

		s.mutex.Lock()
	}

	current := &upload{done: make(chan struct{})}
	s.uploads[key] = current
	s.mutex.Unlock()

	current.err = s.put(ctx, key, body, size)

	s.mutex.Lock()
	delete(s.uploads, key)
	s.mutex.Unlock()
	close(current.done)

	return current.err
}

// put uploads `body` to `key` unless the bucket already has an object there.
func (s *Store) put(ctx context.Context, key string, body io.Reader, size int64) error {
	if s.exists(ctx, key) {
		return nil
	}

	input := &transfermanager.UploadObjectInput{
		Body:   body,
		Bucket: aws.String(s.config.Bucket),
		Key:    aws.String(s.key(key)),
	}

	if size >= 0 {
		input.ContentLength = aws.Int64(size)
	}

	_, err := s.transfers.UploadObject(ctx, input)

	var responseError *awshttp.ResponseError
	if errors.As(err, &responseError) && responseError.HTTPStatusCode() == http.StatusTooManyRequests && s.exists(ctx, key) {
		return nil
	}

	return err
}

// exists reports whether the bucket, not the read endpoint, has an object at `key`.
func (s *Store) exists(ctx context.Context, key string) bool {
	_, err := s.s3Client.HeadObject(ctx, &awss3.HeadObjectInput{
		Bucket: aws.String(s.config.Bucket),
		Key:    aws.String(s.key(key)),
	})

	return err == nil
}

// List yields the objects whose keys start with `prefix`, listed through the S3 API.
func (s *Store) List(ctx context.Context, prefix string) iter.Seq2[store.Entry, error] {
	return func(yield func(store.Entry, error) bool) {
		root := s.key("")
		if root != "" {
			root += "/"
		}

		pages := awss3.NewListObjectsV2Paginator(s.s3Client, &awss3.ListObjectsV2Input{
			Bucket: aws.String(s.config.Bucket),
			Prefix: aws.String(root + prefix),
		})

		for pages.HasMorePages() {
			page, err := pages.NextPage(ctx)
			if err != nil {
				yield(store.Entry{}, err)
				return
			}

			for _, object := range page.Contents {
				entry := store.Entry{
					Key:      strings.TrimPrefix(aws.ToString(object.Key), root),
					Modified: aws.ToTime(object.LastModified),
				}

				if !yield(entry, nil) {
					return
				}
			}
		}
	}
}

// Stat returns the size of the object at `key`, or `store.ErrNotFound` if there's none.
func (s *Store) Stat(ctx context.Context, key string) (int64, error) {
	if s.config.ReadEndpoint != "" {
		body, size, err := s.read(ctx, http.MethodHead, key)
		if err == nil {
			body.Close()
		}

		if err == nil || errors.Is(err, store.ErrNotFound) {
			return size, err
		}
	}

	output, err := s.s3Client.HeadObject(ctx, &awss3.HeadObjectInput{
		Bucket: aws.String(s.config.Bucket),
		Key:    aws.String(s.key(key)),
	})

	var notFound *types.NotFound
	if errors.As(err, &notFound) {
		return 0, store.ErrNotFound
	} else if err != nil {
		return 0, err
	}

	return aws.ToInt64(output.ContentLength), nil
}

// read requests the object at `key` from the read endpoint. A `404 Not Found` is
// `store.ErrNotFound`, and any other failure is an error the caller falls back to the S3 API on.
func (s *Store) read(ctx context.Context, method string, key string) (io.ReadCloser, int64, error) {
	response, err := s.request(ctx, method, key, nil)
	if err != nil {
		return nil, 0, err
	}

	body := drainingBody{response.Body}

	switch {
	case response.StatusCode == http.StatusOK && response.ContentLength >= 0:
		return body, response.ContentLength, nil

	case response.StatusCode == http.StatusNotFound:
		body.Close()
		return nil, 0, store.ErrNotFound

	default:
		body.Close()
		return nil, 0, fmt.Errorf("%s %s: %s", method, response.Request.URL, response.Status)
	}
}

// request sends a request for the object at `key` to the read endpoint, with the read headers and
// `header`.
func (s *Store) request(ctx context.Context, method string, key string, header http.Header) (*http.Response, error) {
	location := s.config.ReadEndpoint + (&url.URL{Path: "/" + s.key(key)}).EscapedPath()

	request, err := http.NewRequestWithContext(ctx, method, location, nil)
	if err != nil {
		return nil, err
	}

	for name, values := range header {
		request.Header[name] = values
	}

	for name, value := range s.config.ReadHeaders {
		request.Header.Set(name, value)
	}

	return s.readClient.Do(request)
}

// drainingBody reads up to 256 KiB of what's left of a response before closing it, as Go's HTTP
// server does with a request body its handler didn't read. Closing an HTTP/2 response early
// cancels its stream, and Cloudflare closes connections that cancel many, failing every request on
// them.
type drainingBody struct {
	io.ReadCloser
}

// Close drains up to 256 KiB of the response, then closes it.
func (b drainingBody) Close() error {
	_, _ = io.CopyN(io.Discard, b.ReadCloser, 256<<10)

	return b.ReadCloser.Close()
}

// key is the bucket key for the store key `key`, under the configured prefix.
func (s *Store) key(key string) string {
	return path.Join(s.config.Prefix, key)
}
